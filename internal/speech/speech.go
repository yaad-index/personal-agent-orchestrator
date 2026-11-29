// Package speech transcribes a recording through an OpenAI-compatible
// transcription endpoint (ADR-0066 point 4). Audio goes only to the endpoint
// the operator configured, and only when one is.
package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Client posts recordings to one endpoint.
type Client struct {
	// URL is the endpoint's base; the audio goes to URL + "/audio/transcriptions".
	URL string
	// Language is the language spoken, or empty for the endpoint to tell.
	Language string
	// Token reads the bearer token for an endpoint that needs one, each time;
	// nil sends none.
	Token func() (string, error)
	HTTP  *http.Client
}

// maxAnswer is the most of an answer read.
const maxAnswer = 1 << 20

// Transcribe returns what is said in data, a recording named name. Its errors
// say what failed, never the token.
func (c Client) Transcribe(ctx context.Context, name string, data []byte) (string, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	// an OpenAI endpoint wants a model; others take it and ignore it
	if err := w.WriteField("model", "whisper-1"); err != nil {
		return "", err
	}
	if c.Language != "" {
		if err := w.WriteField("language", c.Language); err != nil {
			return "", err
		}
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/audio/transcriptions", &body)
	if err != nil {
		return "", errors.New("the transcription endpoint's address is not usable")
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	token := ""
	if c.Token != nil {
		if token, err = c.Token(); err != nil {
			return "", fmt.Errorf("the transcription endpoint's credential: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 3 * time.Minute}
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("the transcription endpoint could not be reached")
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil || len(b) > maxAnswer {
		return "", errors.New("the transcription endpoint's answer could not be read")
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(b))
		if token != "" {
			msg = strings.ReplaceAll(msg, token, "***")
		}
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		return "", fmt.Errorf("the transcription endpoint answered %d: %s", resp.StatusCode, msg)
	}
	var out struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.Text == nil {
		return "", errors.New("the transcription endpoint's answer has no text")
	}
	return strings.TrimSpace(*out.Text), nil
}
