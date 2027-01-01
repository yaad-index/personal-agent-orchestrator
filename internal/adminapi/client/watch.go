package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// Watch calls fn for each line of the agent's output, the recent past first, until
// ctx is done (a nil return) or the server ends the watch, which it reports as an
// error with the server's words.
func (c *Client) Watch(ctx context.Context, agent string, level, entries int, fn func(apitypes.WatchLineJSON)) error {
	q := url.Values{}
	if level > 0 {
		q.Set("level", strconv.Itoa(level))
	}
	if entries > 0 {
		q.Set("entries", strconv.Itoa(entries))
	}
	u := c.URL + "/v1/watch/" + url.PathEscape(agent)
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.http().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return apiError(resp)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	event := ""
	for sc.Scan() {
		line := sc.Text()
		if e, ok := strings.CutPrefix(line, "event: "); ok {
			event = e
			continue
		}
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		switch event {
		case "line":
			var l apitypes.WatchLineJSON
			if json.Unmarshal([]byte(data), &l) == nil {
				fn(l)
			}
		case "end":
			var e struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal([]byte(data), &e)
			if e.Error == "" {
				e.Error = "the watch ended"
			}
			return errors.New(e.Error)
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}
