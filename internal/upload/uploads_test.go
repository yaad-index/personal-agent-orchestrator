package upload

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/msgstore"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/rejected"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
)

type assignedSession struct{ received []string }

func (*assignedSession) Alive(context.Context, string) bool         { return false }
func (*assignedSession) Launch(context.Context, core.Profile) error { return nil }
func (p *assignedSession) Deliver(_ context.Context, a core.Profile, m core.Message) error {
	p.received = append(p.received, a.Name+" "+m.Text)
	return nil
}

type uploadTest struct {
	t       *testing.T
	s       *Server
	session *assignedSession
	handler http.Handler
	url     string
}

func newUploadTest(t *testing.T) *uploadTest {
	dir := t.TempDir()
	reg := registry.New()
	require.NoError(t, reg.AddTemp(core.Profile{Name: "worker"}, registry.TempInfo{}))
	store, err := msgstore.Open(filepath.Join(dir, "messages.db"), 100)
	require.NoError(t, err)
	rejects, err := rejected.Open(filepath.Join(dir, "rejects.db"), rejected.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close(); _ = rejects.Close() })
	session := &assignedSession{}
	layer := comm.New(store, route.New(reg, session, session))
	x := &uploadTest{t: t, session: session, s: New(dir, 64<<20, reg, rejects, layer.ReceiveAsOperator)}
	x.restart()
	return x
}

func (x *uploadTest) restart() {
	s := x.s
	x.s = New(filepath.Dir(s.root), s.limit, s.reg, s.rejects, s.receive)
	x.handler = x.s.Handler(Operator)
}

func (x *uploadTest) request(method string, b []byte, headers map[string]string, status int) *httptest.ResponseRecorder {
	x.t.Helper()
	r := httptest.NewRequest(method, x.url, bytes.NewReader(b))
	r.Header.Set("Tus-Resumable", "1.0.0")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	x.handler.ServeHTTP(w, r)
	require.Equal(x.t, status, w.Code, w.Body.String())
	return w
}

func (x *uploadTest) create(n int, sum [32]byte, status int) string {
	x.url = "/v1/uploads/"
	enc := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }
	w := x.request("POST", nil, map[string]string{"Upload-Length": fmt.Sprint(n), "Upload-Metadata": "agent " + enc("worker") + ",filename " + enc("../a.txt") + ",filetype " + enc("text/plain") + ",caption " + enc("hello") + ",sha256 " + enc(fmt.Sprintf("%x", sum))}, status)
	x.url = w.Header().Get("Location")
	return w.Body.String()
}

func (x *uploadTest) patch(offset int, data []byte, status int) {
	sum := sha256.Sum256(data)
	if status == 460 {
		sum[0]++
	}
	x.request("PATCH", data, map[string]string{"Upload-Offset": fmt.Sprint(offset), "Content-Type": "application/offset+octet-stream", "Upload-Checksum": "sha256 " + base64.StdEncoding.EncodeToString(sum[:])}, status)
}

func TestUploadUnknownCaller(t *testing.T) {
	x := newUploadTest(t)
	x.handler = x.s.Handler(0)
	x.create(0, sha256.Sum256(nil), 403)
	require.NoDirExists(t, x.s.root)
}

func TestUploadResumeAndChannelNotice(t *testing.T) {
	x := newUploadTest(t)
	sum := sha256.Sum256([]byte("abcd"))
	x.create(4, sum, 201)
	x.handler = x.s.Handler(0)
	x.patch(0, []byte("ab"), 403)
	x.request("HEAD", nil, nil, 403)
	x.request("DELETE", nil, nil, 403)
	x.handler = x.s.Handler(Operator)
	x.patch(0, []byte("ab"), 204)
	x.patch(2, []byte("cd"), 460)
	require.Empty(t, x.session.received)
	dir := filepath.Join(filepath.Dir(x.s.root), egress.InboxDir, "worker")
	require.NoDirExists(t, dir)
	part := filepath.Join(x.s.root, filepath.Base(x.url), "part")
	require.NoError(t, os.WriteFile(part, []byte("abc"), 0600))
	x.restart()
	require.Equal(t, "2", x.request("HEAD", nil, nil, 200).Header().Get("Upload-Offset"))
	x.patch(0, []byte("cd"), 409)
	x.patch(2, []byte("cd"), 204)
	require.Equal(t, "4", x.request("HEAD", nil, nil, 200).Header().Get("Upload-Offset"))
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)
	info, err := files[0].Info()
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	a := core.Attachment{Name: "a.txt", MIME: "text/plain", Ref: filepath.Join(dir, info.Name())}
	b, err := os.ReadFile(a.Ref)
	require.NoError(t, err)
	require.Equal(t, sum, sha256.Sum256(b))
	require.Equal(t, []string{"worker " + MediaText("file", a, 4, "hello")}, x.session.received)
}

func TestUploadLimitCancelExpiryAndRefusals(t *testing.T) {
	x := newUploadTest(t)
	sum := sha256.Sum256([]byte("ab"))
	require.Contains(t, x.create(65<<20, sum, 413), "ui_upload_max_mb")
	require.NoDirExists(t, x.s.root)
	for _, cancel := range []bool{true, false} {
		x.create(2, sum, 201)
		x.patch(0, []byte("a"), 204)
		if cancel {
			x.request("DELETE", nil, nil, 204)
		} else {
			x.s.sweep(time.Now().Add(25 * time.Hour))
		}
		entries, err := os.ReadDir(x.s.root)
		require.NoError(t, err)
		require.Empty(t, entries)
	}
	x.create(2, sum, 201)
	x.patch(0, []byte("ac"), 422)
	x.create(2, sum, 201)
	require.NoError(t, x.s.reg.Remove("worker"))
	x.request("HEAD", nil, nil, 200)
	x.patch(0, []byte("ab"), 404)
	x.request("DELETE", nil, nil, 204)
	x.create(2, sum, 404)
	entries, err := x.s.rejects.List()
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, 4, entries[0].Count)
	require.Empty(t, x.session.received)
}

func TestUploadBoundedMemory(t *testing.T) {
	x := newUploadTest(t)
	data := make([]byte, 32<<20)
	x.create(len(data), sha256.Sum256(data), 201)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	x.patch(0, data, 204)
	runtime.ReadMemStats(&after)
	require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(8<<20))
}

func TestUploadEmptyAndSHA1(t *testing.T) {
	x := newUploadTest(t)
	x.create(0, sha256.Sum256(nil), 201)
	require.Len(t, x.session.received, 1)
	x.request("DELETE", nil, nil, 409)
	data := []byte("ab")
	x.create(2, sha256.Sum256(data), 201)
	sum := sha1.Sum(data)
	x.request("PATCH", data, map[string]string{"Upload-Offset": "0", "Content-Type": "application/offset+octet-stream", "Upload-Checksum": "sha1 " + base64.StdEncoding.EncodeToString(sum[:])}, 204)
	require.Len(t, x.session.received, 2)
}

func TestUploadInterruptedChunk(t *testing.T) {
	x := newUploadTest(t)
	x.create(2, sha256.Sum256([]byte("ab")), 201)
	x.patch(0, []byte("a"), 460)
	dir := filepath.Join(x.s.root, filepath.Base(x.url))
	r := httptest.NewRequest("PATCH", x.url, io.MultiReader(bytes.NewBufferString("a"), iotest.ErrReader(io.ErrUnexpectedEOF)))
	r.Header.Set("Upload-Checksum", "sha256 invalid")
	w := httptest.NewRecorder()
	require.False(t, x.s.patch(w, r, dir, &upload{Length: 2}))
	require.Equal(t, 400, w.Code)
	entries, err := x.s.rejects.List()
	require.NoError(t, err)
	require.Empty(t, entries)
	part := filepath.Join(dir, "part")
	data, err := os.ReadFile(part)
	require.NoError(t, err)
	require.Empty(t, data)
	require.NoError(t, os.Remove(part))
	x.request("HEAD", nil, nil, 404)
	x.patch(0, []byte("ab"), 404)
	x.request("DELETE", nil, nil, 204)
}

func TestUploadReceiveFailure(t *testing.T) {
	for _, stored := range []bool{false, true} {
		x := newUploadTest(t)
		var path string
		x.s.receive = func(_ context.Context, in comm.Inbound) (comm.Delivery, error) {
			path = in.Attachments[0].Ref
			if !stored {
				return comm.Delivery{}, fmt.Errorf("refused")
			}
			return comm.Delivery{Results: []route.Result{{Err: fmt.Errorf("launch failed")}}}, nil
		}
		data := []byte("ab")
		x.create(2, sha256.Sum256(data), 201)
		if stored {
			x.patch(0, data, 424)
			require.Equal(t, "failed", x.request("HEAD", nil, nil, 200).Header().Get("Upload-Delivery"))
		} else {
			x.patch(0, data, 422)
		}
		require.NotEmpty(t, path)
		if stored {
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, data, got)
			x.request("DELETE", nil, nil, 409)
		} else {
			require.NoFileExists(t, path)
			require.NoDirExists(t, filepath.Join(x.s.root, filepath.Base(x.url)))
		}
	}
}
