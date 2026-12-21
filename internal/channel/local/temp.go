package local

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
)

// Errors a TempAPI returns, which the server turns into status codes. The
// implementation wraps its own errors in these.
var (
	// ErrNotFound is a 404: no such agent, recipe or harvest.
	ErrNotFound = errors.New("not found")
	// ErrConflict is a 409: the name is taken, or its files are still there.
	ErrConflict = errors.New("conflict")
	// ErrBadRequest is a 400.
	ErrBadRequest = errors.New("bad request")
	// ErrNotReady is a 502: the agent was created but did not become ready.
	ErrNotReady = errors.New("agent not ready")
	// ErrForbidden is a 403.
	ErrForbidden = errors.New("forbidden")
	// ErrBusy is a 429: the node is doing as much of this as it allows.
	ErrBusy = errors.New("busy")
	// ErrTooBig is a 413: what was sent would take something over its limits.
	ErrTooBig = errors.New("too big")
)

// AgentJSON is one temporary agent as listed.
type AgentJSON struct {
	Name    string `json:"name"`
	Recipe  string `json:"recipe"`
	Channel string `json:"channel"`
	// Node is the node that holds the agent; empty is the node asked.
	Node         string    `json:"node,omitempty"`
	State        string    `json:"state"`
	Flag         string    `json:"flag"`
	Created      time.Time `json:"created"`
	LastActivity time.Time `json:"last_activity"`
	// Stale says the agent was taken back after a restart of pao and has not
	// reached pao on a new link since; it is apart from Flag.
	Stale bool `json:"stale,omitempty"`
}

// KillJSON is what a kill reports.
type KillJSON struct {
	Harvest     harvest.Manifest `json:"harvest"`
	WorkdirKept bool             `json:"workdir_kept"`
	// NotCollected is an end without a harvest, as asked (ADR-0092): Harvest
	// is then empty.
	NotCollected bool `json:"not_collected,omitempty"`
}

// SpawnRequestJSON asks for a temporary agent.
type SpawnRequestJSON struct {
	Recipe  string `json:"recipe"`
	Name    string `json:"name"`
	Channel string `json:"channel"`
	// Node is the node to start it on; empty is this node.
	Node string `json:"node,omitempty"`
	// Tags are tags for the agent besides its recipe's.
	Tags []string `json:"tags,omitempty"`
	// User is the person the agent belongs to; empty is the node's owner,
	// whom the operator acts for (ADR-0078).
	User string `json:"user,omitempty"`
	// TakeOver lets the agent take a channel that has an agent, until it ends,
	// when the channel's agent is put back; without it such a spawn is refused
	// (ADR-0079).
	TakeOver bool `json:"take_over,omitempty"`
	// Mode is the agent's own permission mode, ask, auto, skip or plan (ADR-0094);
	// empty sets none, which is ask unless a tag it carries sets one.
	Mode string `json:"mode,omitempty"`
	// Checkout is a ref its workdir checks out in place of its recipe's: a
	// pull request's head (pull/<n>/head), a branch, a tag or a commit.
	Checkout string `json:"checkout,omitempty"`
	// Seed makes its workdir from a harvest, in place of the recipe's source:
	// the id of any harvest the operator may read (ADR-0096), or "latest", the
	// newest of the recipe's lineage. Empty starts it fresh (ADR-0089).
	Seed string `json:"seed,omitempty"`
}

// LeftJSON is a temporary agent a restart left behind (ADR-0084): pao has no
// record of it, but its workdir is there, and its session may still run. The
// operator's kill ends it and harvests its workdir.
type LeftJSON struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
}

// SpawnJSON is the answer to a spawn.
type SpawnJSON struct {
	Name string `json:"name"`
}

// TempAPI is the operator's temporary-agent surface. The server calls it on
// behalf of the operator, the only caller the bearer token identifies.
type TempAPI interface {
	// Spawn returns the agent's name; on ErrNotReady it still returns the name.
	// Its node is the node to start it on; empty is this node.
	Spawn(ctx context.Context, req SpawnRequestJSON) (string, error)
	// Kill ends a temporary agent, harvesting it first unless noCollect.
	Kill(ctx context.Context, name string, noCollect bool) (KillJSON, error)
	// Collect harvests a stopped agent the operator launched without ending
	// it (ADR-0121 point 3).
	Collect(ctx context.Context, name string) (harvest.Manifest, error)
	Agents() []AgentJSON
	// Left lists the temporary agents a restart left behind on this node.
	Left(ctx context.Context) ([]LeftJSON, error)
	// Harvests lists those held on node; empty is this node.
	Harvests(ctx context.Context, node string) ([]harvest.Manifest, error)
	// Lineage lists this node's harvests of agents spawned from recipe,
	// newest first: what a launch from it may be seeded from (ADR-0089).
	Lineage(ctx context.Context, recipe string) ([]harvest.Manifest, error)
	// A harvest on another node has an id qualified by it, as "node:id".
	Harvest(ctx context.Context, id string) (harvest.Manifest, error)
	HarvestFile(ctx context.Context, id, path string) ([]byte, error)
	DeleteHarvest(ctx context.Context, id string) error
	// AddHarvestFile, DeleteHarvestFile and LabelHarvest change one of this
	// node's harvests, and return it as it is now.
	AddHarvestFile(ctx context.Context, id, path string, r io.Reader) (harvest.Manifest, error)
	DeleteHarvestFile(ctx context.Context, id, path string) (harvest.Manifest, error)
	LabelHarvest(ctx context.Context, id, label string) (harvest.Manifest, error)
}

// WithTemp serves the temporary-agent routes.
func WithTemp(t TempAPI) Option { return func(s *Server) { s.temp = t } }

func (s *Server) registerTemp(mux *http.ServeMux) {
	if s.temp == nil {
		return
	}
	mux.HandleFunc("POST /v1/temp", s.auth(s.spawn))
	mux.HandleFunc("GET /v1/temp", s.auth(s.listTemp))
	mux.HandleFunc("DELETE /v1/temp/{name}", s.auth(s.killTemp))
	mux.HandleFunc("POST /v1/temp/{name}/collect", s.auth(s.collectTemp))
	mux.HandleFunc("GET /v1/temp/left", s.auth(s.listLeft))
	mux.HandleFunc("GET /v1/harvests", s.auth(s.listHarvests))
	mux.HandleFunc("GET /v1/recipes/{name}/harvests", s.auth(s.listLineage))
	mux.HandleFunc("GET /v1/harvests/{id}", s.auth(s.getHarvest))
	mux.HandleFunc("GET /v1/harvests/{id}/file", s.auth(s.getHarvestFile))
	mux.HandleFunc("DELETE /v1/harvests/{id}", s.auth(s.deleteHarvest))
	mux.HandleFunc("PUT /v1/harvests/{id}/file", s.auth(s.addHarvestFile))
	mux.HandleFunc("DELETE /v1/harvests/{id}/file", s.auth(s.deleteHarvestFile))
	mux.HandleFunc("PATCH /v1/harvests/{id}", s.auth(s.labelHarvest))
}

func tempStatus(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrConflict):
		return http.StatusConflict
	case errors.Is(err, ErrBadRequest):
		return http.StatusBadRequest
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, ErrNotReady):
		return http.StatusBadGateway
	case errors.Is(err, ErrBusy):
		return http.StatusTooManyRequests
	case errors.Is(err, ErrTooBig):
		return http.StatusRequestEntityTooLarge
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) spawn(w http.ResponseWriter, r *http.Request) {
	var req SpawnRequestJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.Recipe == "" {
		writeError(w, http.StatusBadRequest, "a spawn request names a recipe")
		return
	}
	name, err := s.temp.Spawn(r.Context(), req)
	if err != nil {
		if name != "" {
			// Created but not ready: the caller needs the name to inspect or kill it.
			writeJSON(w, tempStatus(err), map[string]string{"error": err.Error(), "name": name})
			return
		}
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, SpawnJSON{Name: name})
}

func (s *Server) listTemp(w http.ResponseWriter, _ *http.Request) {
	agents := s.temp.Agents()
	if agents == nil {
		agents = []AgentJSON{}
	}
	writeJSON(w, http.StatusOK, agents)
}

func (s *Server) listLeft(w http.ResponseWriter, r *http.Request) {
	left, err := s.temp.Left(r.Context())
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if left == nil {
		left = []LeftJSON{}
	}
	writeJSON(w, http.StatusOK, left)
}

func (s *Server) killTemp(w http.ResponseWriter, r *http.Request) {
	var noCollect bool
	switch r.URL.Query().Get("collect") {
	case "", "true":
	case "false":
		noCollect = true
	default:
		writeError(w, http.StatusBadRequest, "collect is true or false")
		return
	}
	res, err := s.temp.Kill(r.Context(), r.PathValue("name"), noCollect)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) collectTemp(w http.ResponseWriter, r *http.Request) {
	m, err := s.temp.Collect(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) listHarvests(w http.ResponseWriter, r *http.Request) {
	hs, err := s.temp.Harvests(r.Context(), r.URL.Query().Get("node"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if hs == nil {
		hs = []harvest.Manifest{}
	}
	writeJSON(w, http.StatusOK, hs)
}

func (s *Server) listLineage(w http.ResponseWriter, r *http.Request) {
	hs, err := s.temp.Lineage(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	if hs == nil {
		hs = []harvest.Manifest{}
	}
	writeJSON(w, http.StatusOK, hs)
}

func (s *Server) getHarvest(w http.ResponseWriter, r *http.Request) {
	m, err := s.temp.Harvest(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) getHarvestFile(w http.ResponseWriter, r *http.Request) {
	data, err := s.temp.HarvestFile(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	// A harvested file is the agent's content: it is downloaded, never shown in
	// the node's own origin, where a page could act with the operator's session.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(r.URL.Query().Get("path"))}))
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	_, _ = w.Write(data)
}

func (s *Server) deleteHarvest(w http.ResponseWriter, r *http.Request) {
	if err := s.temp.DeleteHarvest(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// addHarvestFile adds the request's body as a file of the harvest, at the
// path the query names.
func (s *Server) addHarvestFile(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, harvest.MaxBytes)
	m, err := s.temp.AddHarvestFile(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"), body)
	if errors.As(err, new(*http.MaxBytesError)) {
		writeError(w, http.StatusRequestEntityTooLarge, harvest.ErrTooBig.Error())
		return
	}
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) deleteHarvestFile(w http.ResponseWriter, r *http.Request) {
	m, err := s.temp.DeleteHarvestFile(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// HarvestLabelJSON names a harvest; an empty label takes its name away.
type HarvestLabelJSON struct {
	Label *string `json:"label"`
}

func (s *Server) labelHarvest(w http.ResponseWriter, r *http.Request) {
	var req HarvestLabelJSON
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil || req.Label == nil {
		writeError(w, http.StatusBadRequest, "a change to a harvest sets its label")
		return
	}
	m, err := s.temp.LabelHarvest(r.Context(), r.PathValue("id"), *req.Label)
	if err != nil {
		writeError(w, tempStatus(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// --- client ---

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

// Spawn asks the node for a temporary agent and returns its name. When the
// agent was created but did not become ready, the name comes back with the
// error, so it can be inspected or killed.
func (c *Client) Spawn(ctx context.Context, recipe, name, channel, node string, tags ...string) (string, error) {
	return c.SpawnAs(ctx, SpawnRequestJSON{Recipe: recipe, Name: name, Channel: channel, Node: node, Tags: tags})
}

// SpawnAs is Spawn with every part of the request given, the user included.
func (c *Client) SpawnAs(ctx context.Context, sr SpawnRequestJSON) (string, error) {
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

// Kill tears a temporary agent down and returns what was harvested, or, with
// noCollect, ends it with nothing kept (ADR-0092).
func (c *Client) Kill(ctx context.Context, name string, noCollect bool) (KillJSON, error) {
	var out KillJSON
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

// Agents lists the temporary agents.
func (c *Client) Agents(ctx context.Context) ([]AgentJSON, error) {
	var out []AgentJSON
	err := c.do(ctx, http.MethodGet, "/v1/temp", nil, http.StatusOK, &out)
	return out, err
}

// Harvests lists the harvests on node, or on the node asked when node is empty.
func (c *Client) Harvests(ctx context.Context, node string) ([]harvest.Manifest, error) {
	var out []harvest.Manifest
	path := "/v1/harvests"
	if node != "" {
		path += "?node=" + url.QueryEscape(node)
	}
	err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out)
	return out, err
}

// Lineage lists the harvests of agents spawned from recipe, newest first:
// what a launch from it may be seeded from.
func (c *Client) Lineage(ctx context.Context, recipe string) ([]harvest.Manifest, error) {
	var out []harvest.Manifest
	err := c.do(ctx, http.MethodGet, "/v1/recipes/"+url.PathEscape(recipe)+"/harvests", nil, http.StatusOK, &out)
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

// AddHarvestFile adds data as the file at path of a harvest of this node.
func (c *Client) AddHarvestFile(ctx context.Context, id, path string, data []byte) (harvest.Manifest, error) {
	var out harvest.Manifest
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.URL+harvestFilePath(id, path), bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.http().Do(req)
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		return out, apiError(resp)
	}
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

// DeleteHarvestFile deletes the file at path from a harvest of this node.
func (c *Client) DeleteHarvestFile(ctx context.Context, id, path string) (harvest.Manifest, error) {
	var out harvest.Manifest
	err := c.do(ctx, http.MethodDelete, harvestFilePath(id, path), nil, http.StatusOK, &out)
	return out, err
}

// LabelHarvest names a harvest of this node; an empty label takes its name
// away.
func (c *Client) LabelHarvest(ctx context.Context, id, label string) (harvest.Manifest, error) {
	var out harvest.Manifest
	err := c.do(ctx, http.MethodPatch, "/v1/harvests/"+url.PathEscape(id), HarvestLabelJSON{Label: &label}, http.StatusOK, &out)
	return out, err
}
