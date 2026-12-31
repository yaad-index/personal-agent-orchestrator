package adminapi

import (
	"context"
	"net/http"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// WithQuestions serves the approval questions waiting on this node at
// GET /v1/questions, oldest first.
func WithQuestions(list func() []apitypes.QuestionJSON) Option {
	return func(s *Server) { s.questions = list }
}

// WithChannels serves the node's channels at GET /v1/channels.
func WithChannels(list []apitypes.ChannelJSON) Option { return func(s *Server) { s.channels = list } }

// WithLaunchProfiles serves the launchProfiles an agent can be spawned from at
// GET /v1/launch-profiles.
func WithLaunchProfiles(list func() ([]apitypes.LaunchProfileJSON, error)) Option {
	return func(s *Server) { s.launchProfiles = list }
}

// WithLaunchProfileFailures serves the profile files the node left out at
// GET /v1/launch-profile-failures.
func WithLaunchProfileFailures(list func() ([]apitypes.LaunchProfileFailureJSON, error)) Option {
	return func(s *Server) { s.launchProfileFailures = list }
}

// WithTags serves the tags the node knows at GET /v1/tags, for the UI to offer
// in place of free text.
func WithTags(list func() ([]apitypes.TagJSON, error)) Option {
	return func(s *Server) { s.tags = list }
}

// WithBundles serves the tags as bundles at GET /v1/bundles, for the UI's
// Tags page.
func WithBundles(list func(ctx context.Context) ([]apitypes.BundleJSON, error)) Option {
	return func(s *Server) { s.bundles = list }
}

func (s *Server) registerOperate(mux *http.ServeMux) {
	if s.questions != nil {
		mux.HandleFunc("GET /v1/questions", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, s.questions())
		}))
	}
	if s.channels != nil {
		mux.HandleFunc("GET /v1/channels", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, s.channels)
		}))
	}
	if s.launchProfiles != nil {
		mux.HandleFunc("GET /v1/launch-profiles", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			list, err := s.launchProfiles()
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
	if s.launchProfileFailures != nil {
		mux.HandleFunc("GET /v1/launch-profile-failures", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			list, err := s.launchProfileFailures()
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
	if s.tags != nil {
		mux.HandleFunc("GET /v1/tags", s.auth(func(w http.ResponseWriter, _ *http.Request) {
			list, err := s.tags()
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
	if s.bundles != nil {
		mux.HandleFunc("GET /v1/bundles", s.auth(func(w http.ResponseWriter, r *http.Request) {
			list, err := s.bundles(r.Context())
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, list)
		}))
	}
}
