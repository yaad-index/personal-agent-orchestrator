package userapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/reach"
)

// watch follows one of the person's agents as server-sent events, as the
// admin's watch does, until the page goes away. The lines go to this request
// alone and change nothing for the agent.
func (s *Server) watch(w http.ResponseWriter, r *http.Request, c reach.Caller) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	q := r.URL.Query()
	level, entries := 0, 0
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
	var (
		mu   sync.Mutex
		done = make(chan struct{})
	)
	defer close(done)
	write := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprintf(w, format, args...)
		fl.Flush()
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
			go func() {
				t := time.NewTicker(s.cfg.Heartbeat)
				defer t.Stop()
				for {
					select {
					case <-done:
						return
					case <-t.C:
						write(": keepalive\n\n")
					}
				}
			}()
		}
	}
	err := s.f.Watch.Watch(r.Context(), c, r.PathValue("name"), level, entries, opened, func(l apitypes.WatchLineJSON) error {
		b, err := json.Marshal(l)
		if err != nil {
			return err
		}
		write("event: line\ndata: %s\n\n", b)
		return r.Context().Err()
	})
	switch {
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
