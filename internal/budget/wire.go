package budget

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// ReportPath is where an agent's status line reports its account's limits on
// the node's gate socket (ADR-0110 point 2).
const ReportPath = "/v1/budget/report"

// reportJSON is a report on the wire: the share left of each window, in
// percent, when the backend gave a figure.
type reportJSON struct {
	Agent    string      `json:"agent"`
	Called   bool        `json:"called"`
	Week     *windowJSON `json:"week,omitempty"`
	FiveHour *windowJSON `json:"five_hour,omitempty"`
}

type windowJSON struct {
	Left   float64   `json:"left"`
	Resets time.Time `json:"resets,omitzero"`
}

// maxReport bounds a report's body.
const maxReport = 1 << 16

// PostReport sends agent's report to the node at socket.
func PostReport(ctx context.Context, socket, agent string, r Report) error {
	body := reportJSON{Agent: agent, Called: r.Called}
	if f := r.Figure; f != nil {
		body.Week = &windowJSON{Left: f.Week.Left, Resets: f.Week.Resets}
		body.FiveHour = &windowJSON{Left: f.FiveHour.Left, Resets: f.FiveHour.Resets}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", socket)
		},
		DisableKeepAlives: true,
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://pao"+ReportPath, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("the node refused the report (HTTP %d): %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return nil
}

// ReportHandler takes agents' reports into b. account names the account the
// agent draws on, and whether the agent is one of this node's. A report for an
// account whose figure is read rather than reported is refused.
func ReportHandler(b *Book, account func(agent string) (string, bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in reportJSON
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReport))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil || in.Agent == "" || (in.Week == nil) != (in.FiveHour == nil) {
			http.Error(w, "the report is malformed", http.StatusBadRequest)
			return
		}
		name, ok := account(in.Agent)
		if !ok {
			http.Error(w, fmt.Sprintf("no agent %q on this node", in.Agent), http.StatusNotFound)
			return
		}
		rep := Report{Called: in.Called}
		if in.Week != nil {
			rep.Figure = &Figure{Week: Window{Left: in.Week.Left, Resets: in.Week.Resets}, FiveHour: Window{Left: in.FiveHour.Left, Resets: in.FiveHour.Resets}}
		}
		if err := b.Report(name, rep); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errNotReported) {
				status = http.StatusConflict
			}
			slog.Debug("budget: a report was refused", "agent", in.Agent, "account", name, "error", err)
			http.Error(w, err.Error(), status)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
