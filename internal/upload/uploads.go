// Package upload handles resumable transfers to agent inboxes.
package upload

import (
	"context"
	"crypto/rand"
	"crypto/sha1" // Required by tus checksum.
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/comm"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress"
	"github.com/yaad-index/personal-agent-orchestrator/internal/registry"
	"github.com/yaad-index/personal-agent-orchestrator/internal/rejected"
)

// Caller is supplied by the authenticated API surface.
type Caller uint8

const Operator Caller = 1

// New constructs a server with a per-file size limit in bytes.
func New(stateDir string, limitBytes int64, reg *registry.Registry, rejects *rejected.Store, receive func(context.Context, comm.Inbound) (comm.Delivery, error)) *Server {
	return &Server{root: filepath.Join(stateDir, "uploads"), limit: limitBytes, reg: reg, rejects: rejects, receive: receive}
}

// Handler binds the authenticated caller. Creation names the target in
// metadata. Later requests use only the persisted target.
func (s *Server) Handler(caller Caller) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, caller) }
}

func (s *Server) authorize(w http.ResponseWriter, caller Caller, u upload, method string) bool {
	if caller != Operator {
		w.WriteHeader(http.StatusForbidden)
		return false
	}
	// Receipts and cancellation remain available after the agent ends.
	if method == http.MethodHead || method == http.MethodDelete {
		return true
	}
	if _, _, ok := s.reg.Lookup(u.Agent); !ok {
		s.refuse(w, u, 404, "Unknown or ended agent")
		return false
	}
	return true
}

// Server manages staged uploads and delivery receipts.
type Server struct {
	root    string
	limit   int64
	reg     *registry.Registry
	rejects *rejected.Store
	receive func(context.Context, comm.Inbound) (comm.Delivery, error)
	// Serialize changes to each upload without retaining a lock per abandoned ID.
	locks [256]sync.Mutex
}

type upload struct {
	Agent, Name, MIME, Caption, Digest string
	Metadata                           string
	Length, Offset                     int64
	Done, DeliveryFailed               bool
}

func (s *Server) refuse(w http.ResponseWriter, u upload, status int, reason string) {
	if err := s.rejects.Record("ui", "operator", "", rejected.Message, reason, u.Agent+": "+u.Name); err != nil {
		slog.Error("record upload refusal", "error", err)
	}
	http.Error(w, reason, status)
}

// Only the atomically replaced manifest commits an offset. A crash during
// PATCH can leave a longer part, which the next PATCH truncates.
func (u upload) save(dir string) error {
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "next")
	if err = os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "info"))
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request, caller Caller) {
	h := w.Header()
	h.Set("Tus-Resumable", "1.0.0")
	h.Set("Tus-Version", "1.0.0")
	h.Set("Cache-Control", "no-store")
	if r.Method == "OPTIONS" {
		h.Set("Tus-Extension", "creation,termination,checksum")
		h.Set("Tus-Checksum-Algorithm", "sha256,sha1")
		h.Set("Tus-Max-Size", strconv.FormatInt(s.limit, 10))
		w.WriteHeader(204)
		return
	}
	if r.Header.Get("Tus-Resumable") != "1.0.0" {
		w.WriteHeader(412)
		return
	}
	id := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
	if id == "" && r.Method == "POST" {
		s.create(w, r, caller)
		return
	}
	key, err := hex.DecodeString(id)
	if err != nil || len(key) != 16 {
		w.WriteHeader(404)
		return
	}
	mu := &s.locks[key[0]]
	mu.Lock()
	defer mu.Unlock()
	dir := filepath.Join(s.root, id)
	var u upload
	data, err := os.ReadFile(filepath.Join(dir, "info"))
	if err != nil || json.Unmarshal(data, &u) != nil {
		w.WriteHeader(404)
		return
	}
	if !s.authorize(w, caller, u, r.Method) {
		return
	}
	switch r.Method {
	case "DELETE":
		if u.Done {
			http.Error(w, "File already delivered", http.StatusConflict)
			return
		}
		if err := os.RemoveAll(dir); err != nil {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(204)
	case "HEAD":
		// After a crash between inbox rename and receipt, tus must start over.
		if !u.Done {
			if _, err := os.Stat(filepath.Join(dir, "part")); errors.Is(err, os.ErrNotExist) {
				w.WriteHeader(404)
				return
			}
		}
		if u.DeliveryFailed {
			h.Set("Upload-Delivery", "failed")
		}
		h.Set("Upload-Metadata", u.Metadata)
		h.Set("Upload-Length", strconv.FormatInt(u.Length, 10))
		h.Set("Upload-Offset", strconv.FormatInt(u.Offset, 10))
		w.WriteHeader(200)
	case "PATCH":
		if u.Done || r.Header.Get("Upload-Offset") != strconv.FormatInt(u.Offset, 10) {
			w.WriteHeader(409)
			return
		}
		if r.Header.Get("Content-Type") != "application/offset+octet-stream" {
			w.WriteHeader(415)
			return
		}
		if !s.patch(w, r, dir, &u) {
			return
		}
		if u.Offset == u.Length {
			if !s.finish(w, r, dir, &u) {
				return
			}
		} else if err := u.save(dir); err != nil {
			w.WriteHeader(500)
			return
		}
		h.Set("Upload-Offset", strconv.FormatInt(u.Offset, 10))
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

func (s *Server) create(w http.ResponseWriter, r *http.Request, caller Caller) {
	m := map[string]string{}
	for field := range strings.SplitSeq(r.Header.Get("Upload-Metadata"), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(field), " ")
		b, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		m[k] = string(b)
	}
	n, err := strconv.ParseInt(r.Header.Get("Upload-Length"), 10, 64)
	digest, e := hex.DecodeString(m["sha256"])
	if err != nil || n < 0 || e != nil || len(digest) != 32 {
		http.Error(w, "Expected Upload-Length and sha256 metadata", 400)
		return
	}
	u := upload{
		Metadata: r.Header.Get("Upload-Metadata"),
		Agent:    m["agent"], Name: filepath.Base(m["filename"]), MIME: m["filetype"],
		Caption: m["caption"], Digest: hex.EncodeToString(digest), Length: n,
	}
	if m["filename"] == "" {
		u.Name = "file"
	}
	if strings.ContainsAny(u.Name+u.MIME, "\r\n\x00") {
		s.refuse(w, u, 400, "Invalid file metadata")
		return
	}
	if !s.authorize(w, caller, u, r.Method) {
		return
	}
	if n > s.limit {
		s.refuse(w, u, 413, fmt.Sprintf("Exceeds ui_upload_max_mb (%d MB)", s.limit>>20))
		return
	}
	var fs syscall.Statfs_t
	if os.MkdirAll(s.root, 0700) != nil || syscall.Statfs(s.root, &fs) != nil || uint64(n) > uint64(fs.Bavail)*uint64(fs.Bsize) {
		s.refuse(w, u, 507, "Insufficient staging space")
		return
	}
	var key [16]byte
	_, _ = rand.Read(key[:])
	id := hex.EncodeToString(key[:])
	dir := filepath.Join(s.root, id)
	if os.Mkdir(dir, 0700) != nil {
		w.WriteHeader(500)
		return
	}
	if os.WriteFile(filepath.Join(dir, "part"), nil, 0600) != nil || u.save(dir) != nil {
		_ = os.RemoveAll(dir)
		w.WriteHeader(500)
		return
	}
	if n == 0 && !s.finish(w, r, dir, &u) {
		return
	}
	w.Header().Set("Location", r.URL.Path+id)
	w.WriteHeader(201)
}

func (s *Server) patch(w http.ResponseWriter, r *http.Request, dir string, u *upload) bool {
	alg, sum, _ := strings.Cut(r.Header.Get("Upload-Checksum"), " ")
	var h hash.Hash
	switch alg {
	case "sha256":
		h = sha256.New()
	case "sha1":
		h = sha1.New()
	default:
		http.Error(w, "Expected Upload-Checksum", 400)
		return false
	}
	f, err := os.OpenFile(filepath.Join(dir, "part"), os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrNotExist) {
		w.WriteHeader(404)
		return false
	}
	if err != nil {
		w.WriteHeader(500)
		return false
	}
	defer func() { _ = f.Close() }()
	if err = f.Truncate(u.Offset); err == nil {
		_, err = f.Seek(u.Offset, 0)
	}
	if err != nil {
		w.WriteHeader(500)
		return false
	}
	n, err := io.Copy(io.MultiWriter(f, h), http.MaxBytesReader(w, r.Body, u.Length-u.Offset))
	if err != nil || f.Sync() != nil {
		_ = f.Truncate(u.Offset)
		var oversized *http.MaxBytesError
		var disk *os.PathError
		switch {
		case errors.As(err, &oversized):
			s.refuse(w, *u, 400, "Chunk exceeds upload length")
		case err == nil || errors.As(err, &disk) || errors.Is(err, io.ErrShortWrite):
			s.refuse(w, *u, 507, "Disk write failed")
		default:
			http.Error(w, "Incomplete chunk", 400)
		}
		return false
	}
	if base64.StdEncoding.EncodeToString(h.Sum(nil)) != sum {
		_ = f.Truncate(u.Offset)
		http.Error(w, "Chunk checksum mismatch", 460)
		return false
	}
	u.Offset += n
	return true
}

func (s *Server) finish(w http.ResponseWriter, r *http.Request, dir string, u *upload) bool {
	part := filepath.Join(dir, "part")
	f, err := os.Open(part)
	if err != nil {
		w.WriteHeader(500)
		return false
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	_ = f.Close()
	if err != nil || n != u.Length || hex.EncodeToString(h.Sum(nil)) != u.Digest {
		_ = os.RemoveAll(dir)
		s.refuse(w, *u, 422, "Whole-file checksum mismatch")
		return false
	}
	if _, _, ok := s.reg.Lookup(u.Agent); !ok {
		_ = os.RemoveAll(dir)
		s.refuse(w, *u, 404, "Unknown or ended agent")
		return false
	}
	dest := filepath.Join(filepath.Dir(s.root), egress.InboxDir, u.Agent)
	path := filepath.Join(dest, time.Now().UTC().Format("20060102T150405Z")+"-"+filepath.Base(dir)+"-"+KeptName(u.Name))
	if os.MkdirAll(dest, 0700) != nil || os.Rename(part, path) != nil {
		s.refuse(w, *u, 500, "Cannot save file to inbox")
		return false
	}
	a := core.Attachment{Name: u.Name, MIME: u.MIME, Ref: path}
	d, err := s.receive(context.WithoutCancel(r.Context()), comm.Inbound{
		Source: "local", Sender: "operator", Kind: core.MessageContent,
		Target: core.Target{Kind: core.ByName, Value: u.Agent},
		Text:   MediaText("file", a, n, u.Caption), Attachments: []core.Attachment{a},
	})
	if err != nil {
		_ = os.Remove(path)
		_ = os.RemoveAll(dir)
		s.refuse(w, *u, 422, err.Error())
		return false
	}
	// Keep only a receipt so HEAD after a lost final response sees completion.
	u.Done = true
	// The notice already references the file even when launch failed.
	var deliveryErr error
	for _, res := range d.Results {
		if res.Err != nil {
			deliveryErr = res.Err
			break
		}
	}
	u.DeliveryFailed = deliveryErr != nil
	if err = u.save(dir); err != nil {
		_ = os.RemoveAll(dir)
	}
	if deliveryErr != nil {
		http.Error(w, "File saved but delivery failed: "+deliveryErr.Error(), http.StatusFailedDependency)
		return false
	}
	return true
}

// Clean periodically removes expired uploads until the context is canceled.
func (s *Server) Clean(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		s.sweep(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Server) sweep(now time.Time) {
	entries, _ := os.ReadDir(s.root)
	for _, entry := range entries {
		key, err := hex.DecodeString(entry.Name())
		if err != nil || len(key) != 16 {
			continue
		}
		mu := &s.locks[key[0]]
		if !mu.TryLock() {
			continue
		}
		dir := filepath.Join(s.root, entry.Name())
		if st, err := os.Stat(dir); err == nil && now.Sub(st.ModTime()) >= 24*time.Hour {
			_ = os.RemoveAll(dir)
		}
		mu.Unlock()
	}
}
