package adminapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// ChannelConfigAPI is the operator's view and change of the channels pao
// manages (ADR-0055, ADR-0057).
type ChannelConfigAPI interface {
	List(ctx context.Context) (apitypes.ChannelConfigListJSON, error)
	// Put redefines a channel in the managed file, on the same target, owner
	// and provider. A new channel, or one put on another target, owner or
	// provider, is defined only by its owner's claim (ADR-0083).
	Put(ctx context.Context, c apitypes.ChannelConfigJSON) error
	// IssueClaim gives a one-time token for the channel c would define,
	// refusing what defining it would refuse. The channel is defined when its
	// owner posts the token in its conversation.
	IssueClaim(ctx context.Context, c apitypes.ChannelConfigJSON) (apitypes.ClaimTokenJSON, error)
	// Delete removes a channel from the managed file.
	Delete(ctx context.Context, name string) error
}

// WithChannelConfig serves the channel configuration routes.
func WithChannelConfig(a ChannelConfigAPI) Option { return func(s *Server) { s.channelConfig = a } }

func (s *Server) registerChannelConfig(mux routeRegistrar) {
	if s.channelConfig == nil {
		return
	}
	mux.HandleFunc("GET /v1/config/channels", s.auth(func(w http.ResponseWriter, r *http.Request) {
		out, err := s.channelConfig.List(r.Context())
		if err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("PUT /v1/config/channels/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var c apitypes.ChannelConfigJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&c); err != nil {
			writeError(w, http.StatusBadRequest, "the body must be a channel's definition")
			return
		}
		if c.Name != r.PathValue("name") {
			writeError(w, http.StatusBadRequest, "the channel's name is the one in the path")
			return
		}
		if err := s.channelConfig.Put(r.Context(), c); err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /v1/config/channels/{name}/claim", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var c apitypes.ChannelConfigJSON
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&c); err != nil {
			writeError(w, http.StatusBadRequest, "the body must be a channel's definition")
			return
		}
		if c.Name != r.PathValue("name") {
			writeError(w, http.StatusBadRequest, "the channel's name is the one in the path")
			return
		}
		out, err := s.channelConfig.IssueClaim(r.Context(), c)
		if err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("DELETE /v1/config/channels/{name}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		if err := s.channelConfig.Delete(r.Context(), r.PathValue("name")); err != nil {
			writeError(w, tempStatus(err), err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}
