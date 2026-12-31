package local

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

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

func (s *Server) registerChannelConfig(mux *http.ServeMux) {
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

// ChannelConfig lists the configuration's channels.
func (c *Client) ChannelConfig(ctx context.Context) (apitypes.ChannelConfigListJSON, error) {
	var out apitypes.ChannelConfigListJSON
	err := c.do(ctx, http.MethodGet, "/v1/config/channels", nil, http.StatusOK, &out)
	return out, err
}

// PutChannelConfig defines or redefines a channel in the managed file.
func (c *Client) PutChannelConfig(ctx context.Context, ch apitypes.ChannelConfigJSON) error {
	return c.do(ctx, http.MethodPut, "/v1/config/channels/"+url.PathEscape(ch.Name), ch, http.StatusNoContent, nil)
}

// ClaimChannel asks pao for a token the owner of the channel ch would define
// posts in its conversation to define it.
func (c *Client) ClaimChannel(ctx context.Context, ch apitypes.ChannelConfigJSON) (apitypes.ClaimTokenJSON, error) {
	var out apitypes.ClaimTokenJSON
	err := c.do(ctx, http.MethodPost, "/v1/config/channels/"+url.PathEscape(ch.Name)+"/claim", ch, http.StatusOK, &out)
	return out, err
}

// DeleteChannelConfig removes a channel from the managed file.
func (c *Client) DeleteChannelConfig(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/config/channels/"+url.PathEscape(name), nil, http.StatusNoContent, nil)
}
