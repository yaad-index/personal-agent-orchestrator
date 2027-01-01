package userapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// recheck is how often an open watch looks again at whether its session is
// still live and its person still added, when no line is flowing.
const recheck = time.Second

// errSignedOut ends a watch whose session ended while it was open.
var errSignedOut = errors.New("signed out")

// watch follows one of the person's agents as server-sent events, as the
// admin's watch does, until the page goes away or the session ends. The lines
// go to this request alone and change nothing for the agent. The level is 1
// unless the page names another.
func (s *Server) watch(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	q := r.URL.Query()
	level, entries := 1, 0
	for name, dst := range map[string]*int{"level": &level, "entries": &entries} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				writeError(w, http.StatusBadRequest, name+" is a number")
				return
			}
			*dst = n
		}
	}

	// The watch lasts as long as the session: a session signed out, revoked,
	// expired, or of a person since removed stops it before another line.
	ctx, cancel := context.WithCancelCause(r.Context())
	var (
		mu    sync.Mutex
		tasks sync.WaitGroup
	)
	// Every goroutine writing to w has returned before the handler does.
	defer tasks.Wait()
	defer cancel(nil)
	// live is the full check, the person read afresh; each line asks only
	// the session store, which a sign-out or revocation empties at once.
	live := func(check func(*http.Request) bool) bool {
		if check(r) {
			return true
		}
		cancel(errSignedOut)
		return false
	}
	current := func(r *http.Request) bool { _, ok := s.current(r); return ok }
	session := func(r *http.Request) bool { _, ok := s.sessions.Lookup(r); return ok }
	write := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprintf(w, format, args...)
		fl.Flush()
	}
	every := func(d time.Duration, f func()) {
		tasks.Add(1)
		go func() {
			defer tasks.Done()
			t := time.NewTicker(d)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					f()
				}
			}
		}()
	}
	started := false
	opened := func() {
		started = true
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("X-Accel-Buffering", "no")
		mu.Lock()
		w.WriteHeader(http.StatusOK)
		mu.Unlock()
		write(": watching\n\n")
		if s.cfg.Heartbeat > 0 {
			every(s.cfg.Heartbeat, func() { write(": keepalive\n\n") })
		}
		every(s.recheck, func() { live(current) })
	}
	err := s.f.Watch.Watch(ctx, c, r.PathValue("name"), level, entries, opened, func(l apitypes.WatchLineJSON) error {
		if !live(session) {
			return errSignedOut
		}
		b, err := json.Marshal(l)
		if err != nil {
			return err
		}
		write("event: line\ndata: %s\n\n", b)
		return ctx.Err()
	})
	signedOut := errors.Is(context.Cause(ctx), errSignedOut)
	switch {
	case signedOut && !started:
		writeError(w, http.StatusUnauthorized, "sign in first")
	case signedOut:
		b, _ := json.Marshal(map[string]string{"error": "your session ended: sign in again to watch"})
		write("event: end\ndata: %s\n\n", b)
	case err == nil || r.Context().Err() != nil:
	case !started:
		fail(w, err)
	default:
		msg := err.Error()
		if status(err) == http.StatusInternalServerError {
			msg = "the watch ended on the node; the admin can read why in its log"
		}
		b, _ := json.Marshal(map[string]string{"error": msg})
		write("event: end\ndata: %s\n\n", b)
	}
}
