package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
)

type fakeTemp struct {
	spawnName string
	spawnErr  error
	killRes   KillJSON
	killErr   error
	agents    []AgentJSON
	left      []LeftJSON
	harvests  []harvest.Manifest
	harvest   harvest.Manifest
	file      []byte
	err       error

	gotSpawn     [3]string
	gotSeed      string
	gotRecipe    string
	gotTags      []string
	gotUser      string
	gotKill      string
	gotNoCollect bool
	gotCollect   string
	gotID        string
	gotPath      string
	gotLabel     string
}

func (f *fakeTemp) Spawn(_ context.Context, req SpawnRequestJSON) (string, error) {
	f.gotSpawn = [3]string{req.Recipe, req.Name, req.Channel}
	f.gotTags = req.Tags
	f.gotUser = req.User
	f.gotSeed = req.Seed
	return f.spawnName, f.spawnErr
}
func (f *fakeTemp) Kill(_ context.Context, name string, noCollect bool) (KillJSON, error) {
	f.gotKill = name
	f.gotNoCollect = noCollect
	return f.killRes, f.killErr
}
func (f *fakeTemp) Collect(_ context.Context, name string) (harvest.Manifest, error) {
	f.gotCollect = name
	return f.harvest, f.err
}
func (f *fakeTemp) Agents() []AgentJSON { return f.agents }
func (f *fakeTemp) Left(context.Context) ([]LeftJSON, error) {
	return f.left, f.err
}
func (f *fakeTemp) Harvests(_ context.Context) ([]harvest.Manifest, error) {
	return f.harvests, f.err
}
func (f *fakeTemp) Lineage(_ context.Context, recipe string) ([]harvest.Manifest, error) {
	f.gotRecipe = recipe
	return f.harvests, f.err
}
func (f *fakeTemp) Harvest(_ context.Context, id string) (harvest.Manifest, error) {
	f.gotID = id
	return f.harvest, f.err
}
func (f *fakeTemp) HarvestFile(_ context.Context, id, path string) ([]byte, error) {
	f.gotID, f.gotPath = id, path
	return f.file, f.err
}
func (f *fakeTemp) DeleteHarvest(_ context.Context, id string) error { f.gotID = id; return f.err }
func (f *fakeTemp) AddHarvestFile(_ context.Context, id, path string, r io.Reader) (harvest.Manifest, error) {
	f.gotID, f.gotPath = id, path
	b, err := io.ReadAll(r)
	if err != nil {
		return harvest.Manifest{}, err
	}
	f.file = b
	return f.harvest, f.err
}
func (f *fakeTemp) DeleteHarvestFile(_ context.Context, id, path string) (harvest.Manifest, error) {
	f.gotID, f.gotPath = id, path
	return f.harvest, f.err
}
func (f *fakeTemp) LabelHarvest(_ context.Context, id, label string) (harvest.Manifest, error) {
	f.gotID, f.gotLabel = id, label
	return f.harvest, f.err
}

func tempServer(t *testing.T, f *fakeTemp) (*Client, string) {
	t.Helper()
	_, ts := newServer(t, &fakeLayer{}, WithTemp(f))
	return &Client{URL: ts.URL, Token: token}, ts.URL
}

func TestTempRoutesAreAbsentWithoutAnAPI(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{})
	for _, p := range []string{"/v1/temp", "/v1/harvests"} {
		resp := do(t, ts, "GET", p, "", "Bearer "+token)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, p)
	}
}

func TestTempRoutesNeedTheBearerToken(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithTemp(&fakeTemp{}))
	for _, c := range [][2]string{
		{"GET", "/v1/temp"}, {"POST", "/v1/temp"}, {"DELETE", "/v1/temp/a"}, {"GET", "/v1/temp/left"},
		{"GET", "/v1/harvests"}, {"GET", "/v1/harvests/a"}, {"GET", "/v1/harvests/a/file?path=x"}, {"DELETE", "/v1/harvests/a"},
		{"PUT", "/v1/harvests/a/file?path=x"}, {"DELETE", "/v1/harvests/a/file?path=x"}, {"PATCH", "/v1/harvests/a"},
	} {
		for _, auth := range []string{"", "Bearer nope", token} {
			resp := do(t, ts, c[0], c[1], "{}", auth)
			_ = resp.Body.Close()
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "%v with %q", c, auth)
		}
	}
}

func TestSpawnPassesTheRequestAndReturnsTheName(t *testing.T) {
	f := &fakeTemp{spawnName: "tmp-a"}
	c, _ := tempServer(t, f)
	name, err := c.Spawn(context.Background(), "researcher", "tmp-a", "chat")
	require.NoError(t, err)
	assert.Equal(t, "tmp-a", name)
	assert.Equal(t, [3]string{"researcher", "tmp-a", "chat"}, f.gotSpawn)
}

func TestSpawnWithoutARecipeIsABadRequest(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithTemp(&fakeTemp{}))
	for _, body := range []string{`{}`, `{"recipe":""}`, `not json`, ``} {
		resp := do(t, ts, "POST", "/v1/temp", body, "Bearer "+token)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, body)
	}
}

func TestErrorsBecomeStatusCodes(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{ErrNotFound, 404}, {ErrConflict, 409}, {ErrBadRequest, 400}, {ErrForbidden, 403}, {ErrNotReady, 502},
		{errors.New("disk on fire"), 500},
		{fmt.Errorf("wrapped: %w", ErrNotFound), 404},
	}
	for _, c := range cases {
		f := &fakeTemp{spawnErr: c.err, killErr: c.err, err: c.err}
		cl, _ := tempServer(t, f)
		ctx := context.Background()
		_, err := cl.Spawn(ctx, "r", "", "")
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), fmt.Sprint(c.code)), "spawn %v: %v", c.err, err)
		_, err = cl.Kill(ctx, "a", false)
		assert.True(t, strings.HasPrefix(err.Error(), fmt.Sprint(c.code)), "kill %v: %v", c.err, err)
		_, err = cl.Harvest(ctx, "a")
		assert.True(t, strings.HasPrefix(err.Error(), fmt.Sprint(c.code)), "harvest %v: %v", c.err, err)
		_, err = cl.HarvestFile(ctx, "a", "p")
		assert.True(t, strings.HasPrefix(err.Error(), fmt.Sprint(c.code)), "file %v: %v", c.err, err)
		_, err = cl.Harvests(ctx)
		assert.True(t, strings.HasPrefix(err.Error(), fmt.Sprint(c.code)), "list %v: %v", c.err, err)
		err = cl.DeleteHarvest(ctx, "a")
		assert.True(t, strings.HasPrefix(err.Error(), fmt.Sprint(c.code)), "delete %v: %v", c.err, err)
	}
}

func TestAnAgentThatIsNotReadyStillReturnsItsName(t *testing.T) {
	f := &fakeTemp{spawnName: "tmp-a", spawnErr: fmt.Errorf("%w: pane text", ErrNotReady)}
	c, _ := tempServer(t, f)
	name, err := c.Spawn(context.Background(), "r", "tmp-a", "")
	require.Error(t, err)
	assert.Equal(t, "tmp-a", name)
	assert.True(t, strings.HasPrefix(err.Error(), "502"))
	assert.Contains(t, err.Error(), "pane text")
}

func TestKillAndListAndHarvestRoundTrip(t *testing.T) {
	when := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	f := &fakeTemp{
		killRes:  KillJSON{Harvest: harvest.Manifest{ID: "a-1", Agent: "a", Complete: true}, WorkdirKept: true},
		agents:   []AgentJSON{{Name: "a", Recipe: "r", Channel: "local", State: "running", Flag: "idle", Created: when, LastActivity: when}},
		harvests: []harvest.Manifest{{ID: "a-1", Agent: "a"}},
		harvest:  harvest.Manifest{ID: "a-1", Agent: "a", Files: []harvest.File{{Path: "x", Size: 3}}},
		file:     []byte("raw\x00bytes"),
	}
	c, _ := tempServer(t, f)
	ctx := context.Background()

	res, err := c.Kill(ctx, "a", false)
	require.NoError(t, err)
	assert.Equal(t, "a", f.gotKill)
	assert.Equal(t, "a-1", res.Harvest.ID)
	assert.True(t, res.WorkdirKept)

	agents, err := c.Agents(ctx)
	require.NoError(t, err)
	assert.Equal(t, f.agents, agents)

	hs, err := c.Harvests(ctx)
	require.NoError(t, err)
	require.Len(t, hs, 1)

	m, err := c.Harvest(ctx, "a-1")
	require.NoError(t, err)
	assert.Equal(t, "x", m.Files[0].Path)

	b, err := c.HarvestFile(ctx, "a-1", "dir/with space/x.txt")
	require.NoError(t, err)
	assert.Equal(t, "raw\x00bytes", string(b))
	assert.Equal(t, "dir/with space/x.txt", f.gotPath, "the path survives the query string")

	require.NoError(t, c.DeleteHarvest(ctx, "a-1"))
	assert.Equal(t, "a-1", f.gotID)
}

func TestEmptyListsAreArraysNotNull(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithTemp(&fakeTemp{}))
	for _, p := range []string{"/v1/temp", "/v1/harvests"} {
		resp := do(t, ts, "GET", p, "", "Bearer "+token)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, "[]", strings.TrimSpace(string(body)), p)
	}
}

func TestAHarvestedFileIsServedAsOpaqueBytes(t *testing.T) {
	f := &fakeTemp{file: []byte("<script>alert(1)</script>")}
	_, ts := newServer(t, &fakeLayer{}, WithTemp(f))
	resp := do(t, ts, "GET", "/v1/harvests/a/file?path=x.html", "", "Bearer "+token)
	_ = resp.Body.Close()
	assert.Equal(t, "application/octet-stream", resp.Header.Get("Content-Type"), "agent-written content is never served as a page")
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	assert.Equal(t, `attachment; filename=x.html`, resp.Header.Get("Content-Disposition"), "it is saved, not opened")
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "sandbox", "and were it opened, it would run in no origin")

	resp = do(t, ts, "GET", "/v1/harvests/a/file?path="+url.QueryEscape(`dir/a "b".txt`), "", "Bearer "+token)
	_ = resp.Body.Close()
	assert.Equal(t, `attachment; filename="a \"b\".txt"`, resp.Header.Get("Content-Disposition"), "a name is quoted, never breaking the header")
}

func TestAMountedHandlerIsServedAndAuthenticatesItself(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("mounted:" + r.Header.Get("Authorization")))
	})
	_, ts := newServer(t, &fakeLayer{}, WithMount("/mcp", h))

	resp := do(t, ts, "GET", "/mcp", "", "Bearer any-token-at-all")
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "the server's own token check does not stand in front of a mount: it must decide for itself")
	assert.Equal(t, "mounted:Bearer any-token-at-all", string(body))

	resp = do(t, ts, "GET", "/elsewhere", "", "Bearer "+token)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestSpawnPassesExtraTags(t *testing.T) {
	f := &fakeTemp{spawnName: "tmp-a"}
	c, _ := tempServer(t, f)
	_, err := c.Spawn(context.Background(), "researcher", "tmp-a", "", "night", "late")
	require.NoError(t, err)
	assert.Equal(t, []string{"night", "late"}, f.gotTags)

	_, err = c.Spawn(context.Background(), "researcher", "tmp-b", "")
	require.NoError(t, err)
	assert.Empty(t, f.gotTags, "none unless given")
}

func TestSpawnPassesTheSeedAndALineageIsListedByRecipe(t *testing.T) {
	f := &fakeTemp{spawnName: "tmp-a", harvests: []harvest.Manifest{{ID: "w-1", Recipe: "writer"}}}
	c, _ := tempServer(t, f)
	_, err := c.SpawnAs(context.Background(), SpawnRequestJSON{Recipe: "writer", Seed: "latest"})
	require.NoError(t, err)
	assert.Equal(t, "latest", f.gotSeed)

	hs, err := c.Lineage(context.Background(), "writer")
	require.NoError(t, err)
	assert.Equal(t, "writer", f.gotRecipe)
	assert.Equal(t, f.harvests, hs)

	f.harvests, f.err = nil, nil
	hs, err = c.Lineage(context.Background(), "a b")
	require.NoError(t, err)
	assert.Equal(t, "a b", f.gotRecipe, "the name is escaped on the way")
	assert.NotNil(t, hs)
	assert.Empty(t, hs)
}

func TestTheTemporaryAgentsARestartLeftAreListed(t *testing.T) {
	f := &fakeTemp{}
	_, url := tempServer(t, f)
	resp := send(t, "GET", url+"/v1/temp/left", "", map[string]string{"Authorization": "Bearer " + token}, nil)
	assert.Equal(t, http.StatusOK, resp)
	f.left = []LeftJSON{{Name: "test", Running: true}}
	r, err := http.NewRequest("GET", url+"/v1/temp/left", nil)
	require.NoError(t, err)
	r.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(r)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	var got []LeftJSON
	require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
	assert.Equal(t, []LeftJSON{{Name: "test", Running: true}}, got)
}

// An end without collecting is asked with collect=false and reported as such
// (ADR-0092); any other value of collect is a 400 and ends nothing.
func TestAKillCanBeAskedNotToCollect(t *testing.T) {
	f := &fakeTemp{killRes: KillJSON{NotCollected: true}}
	c, url := tempServer(t, f)
	ctx := context.Background()

	res, err := c.Kill(ctx, "a", true)
	require.NoError(t, err)
	assert.True(t, f.gotNoCollect)
	assert.True(t, res.NotCollected)

	_, err = c.Kill(ctx, "a", false)
	require.NoError(t, err)
	assert.False(t, f.gotNoCollect, "a kill collects unless told not to")

	for q, noCollect := range map[string]bool{"?collect=true": false, "?collect=false": true, "": false} {
		f.gotKill, f.gotNoCollect = "", !noCollect
		code := send(t, "DELETE", url+"/v1/temp/b"+q, "", map[string]string{"Authorization": "Bearer " + token}, nil)
		assert.Equal(t, http.StatusOK, code, q)
		assert.Equal(t, "b", f.gotKill, q)
		assert.Equal(t, noCollect, f.gotNoCollect, q)
	}
	for _, q := range []string{"?collect=no", "?collect=0", "?collect=False"} {
		f.gotKill = ""
		code := send(t, "DELETE", url+"/v1/temp/b"+q, "", map[string]string{"Authorization": "Bearer " + token}, nil)
		assert.Equal(t, http.StatusBadRequest, code, q)
		assert.Empty(t, f.gotKill, "%s ended nothing", q)
	}
}

func TestAHarvestIsChangedThroughItsRoutes(t *testing.T) {
	f := &fakeTemp{harvest: harvest.Manifest{ID: "a-1", Label: "named"}}
	c, _ := tempServer(t, f)
	ctx := context.Background()

	m, err := c.AddHarvestFile(ctx, "a-1", "dir/with space/x.txt", []byte("raw\x00bytes"))
	require.NoError(t, err)
	assert.Equal(t, "a-1", m.ID, "the harvest as it is now")
	assert.Equal(t, "dir/with space/x.txt", f.gotPath)
	assert.Equal(t, "raw\x00bytes", string(f.file), "the body is the file, as sent")

	_, err = c.DeleteHarvestFile(ctx, "a-2", "x.txt")
	require.NoError(t, err)
	assert.Equal(t, [2]string{"a-2", "x.txt"}, [2]string{f.gotID, f.gotPath})

	m, err = c.LabelHarvest(ctx, "a-3", "")
	require.NoError(t, err)
	assert.Equal(t, "named", m.Label)
	assert.Equal(t, [2]string{"a-3", ""}, [2]string{f.gotID, f.gotLabel}, "an empty label takes the name away")
}

func TestAChangeToAHarvestSaysWhyItWasRefused(t *testing.T) {
	_, ts := newServer(t, &fakeLayer{}, WithTemp(&fakeTemp{}))
	for _, body := range []string{"", "{}", `{"label":1}`} {
		resp := do(t, ts, "PATCH", "/v1/harvests/a", body, bearer())
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "%q names no label", body)
	}
	for err, code := range map[error]int{ErrTooBig: http.StatusRequestEntityTooLarge, ErrConflict: http.StatusConflict, ErrNotFound: http.StatusNotFound, ErrBadRequest: http.StatusBadRequest} {
		_, ts := newServer(t, &fakeLayer{}, WithTemp(&fakeTemp{err: err}))
		resp := do(t, ts, "PUT", "/v1/harvests/a/file?path=x", "x", bearer())
		assert.Equal(t, code, resp.StatusCode, "%v", err)
	}
}

func TestCollectRoundTripsAndCarriesItsRefusal(t *testing.T) {
	f := &fakeTemp{harvest: harvest.Manifest{ID: "a-1", Agent: "a", Complete: true}}
	c, _ := tempServer(t, f)
	ctx := context.Background()

	m, err := c.Collect(ctx, "a")
	require.NoError(t, err)
	assert.Equal(t, "a", f.gotCollect)
	assert.Equal(t, "a-1", m.ID)

	f.err = fmt.Errorf("%w: a is running: stop it first", ErrBadRequest)
	_, err = c.Collect(ctx, "a")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "400")
	assert.Contains(t, err.Error(), "stop it first")
}

func TestRemoteRequestsDoNotFallBackToLocalOperations(t *testing.T) {
	f := &fakeTemp{}
	_, ts := newServer(t, &fakeLayer{}, WithTemp(f))
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/v1/temp", `{"recipe":"writer","node":"other"}`, http.StatusBadRequest},
		{"GET", "/v1/harvests?node=other", "", http.StatusBadRequest},
		{"GET", "/v1/mesh", "", http.StatusNotFound},
	} {
		resp := do(t, ts, tc.method, tc.path, tc.body, "Bearer "+token)
		_ = resp.Body.Close()
		assert.Equal(t, tc.status, resp.StatusCode, tc.path)
	}
	assert.Empty(t, f.gotSpawn)
}
