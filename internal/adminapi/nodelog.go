package adminapi

import (
	"encoding/json"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
)

func WithNodeLog(dir string) Option { return func(s *Server) { s.logDir = dir } }
func (s *Server) registerLog(mux *http.ServeMux) {
	if s.logDir == "" {
		return
	}
	mux.HandleFunc("POST /v1/node/log", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var q nodelog.Filter
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&q) != nil {
			writeError(w, 400, "invalid filters")
			return
		}
		out, err := nodelog.Read(s.logDir, q)
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, out)
	}))
}
