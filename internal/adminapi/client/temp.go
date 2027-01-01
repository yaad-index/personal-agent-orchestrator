package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
)

func (c *Client) do(ctx context.Context, method, path string, body any, want int, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != want {
		return apiError(resp)
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*[]byte); ok {
		b, err := io.ReadAll(resp.Body)
		*raw = b
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Spawn asks the node for an agent started from a profile and returns its name. When the
// agent was created but did not become ready, the name comes back with the
// error, so it can be inspected or killed.
func (c *Client) Spawn(ctx context.Context, profile, name, channel string, tags ...string) (string, error) {
	return c.SpawnAs(ctx, apitypes.SpawnRequestJSON{Profile: profile, Name: name, Channel: channel, Tags: tags})
}

// SpawnAs is Spawn with every part of the request given, the user included.
func (c *Client) SpawnAs(ctx context.Context, sr apitypes.SpawnRequestJSON) (string, error) {
	b, err := json.Marshal(sr)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/temp", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.http().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Name  string `json:"name"`
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body)
	if resp.StatusCode == http.StatusCreated {
		return body.Name, nil
	}
	if body.Error == "" {
		body.Error = http.StatusText(resp.StatusCode)
	}
	return body.Name, fmt.Errorf("%d: %s", resp.StatusCode, body.Error)
}

// Kill tears an agent down and returns what was harvested, or, with
// noCollect, ends it with nothing kept (ADR-0092).
func (c *Client) Kill(ctx context.Context, name string, noCollect bool) (apitypes.KillJSON, error) {
	var out apitypes.KillJSON
	path := "/v1/temp/" + url.PathEscape(name)
	if noCollect {
		path += "?collect=false"
	}
	err := c.do(ctx, http.MethodDelete, path, nil, http.StatusOK, &out)
	return out, err
}

// Collect harvests a stopped agent the operator launched, leaving it as it
// is (ADR-0121 point 3).
func (c *Client) Collect(ctx context.Context, name string) (harvest.Manifest, error) {
	var out harvest.Manifest
	err := c.do(ctx, http.MethodPost, "/v1/temp/"+url.PathEscape(name)+"/collect", nil, http.StatusOK, &out)
	return out, err
}

// Agents lists the agents.
func (c *Client) Agents(ctx context.Context) ([]apitypes.AgentJSON, error) {
	var out []apitypes.AgentJSON
	err := c.do(ctx, http.MethodGet, "/v1/temp", nil, http.StatusOK, &out)
	return out, err
}

func (c *Client) Harvests(ctx context.Context) ([]harvest.Manifest, error) {
	var out []harvest.Manifest
	path := "/v1/harvests"
	err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out)
	return out, err
}

// Lineage lists the harvests of agents spawned from profile, newest first:
// what a launch from it may be seeded from.
func (c *Client) Lineage(ctx context.Context, profile string) ([]harvest.Manifest, error) {
	var out []harvest.Manifest
	err := c.do(ctx, http.MethodGet, "/v1/launch-profiles/"+url.PathEscape(profile)+"/harvests", nil, http.StatusOK, &out)
	return out, err
}

// Harvest returns one harvest's manifest.
func (c *Client) Harvest(ctx context.Context, id string) (harvest.Manifest, error) {
	var out harvest.Manifest
	err := c.do(ctx, http.MethodGet, "/v1/harvests/"+url.PathEscape(id), nil, http.StatusOK, &out)
	return out, err
}

// HarvestFile returns one harvested file.
func (c *Client) HarvestFile(ctx context.Context, id, path string) ([]byte, error) {
	var out []byte
	err := c.do(ctx, http.MethodGet, harvestFilePath(id, path), nil, http.StatusOK, &out)
	return out, err
}

// DeleteHarvest removes a harvest.
func (c *Client) DeleteHarvest(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/harvests/"+url.PathEscape(id), nil, http.StatusNoContent, nil)
}

func harvestFilePath(id, path string) string {
	return "/v1/harvests/" + url.PathEscape(id) + "/file?path=" + url.QueryEscape(path)
}
