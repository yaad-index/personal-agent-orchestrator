// Package webui serves pao's two UIs, each a static build embedded in the
// binary. The management UI (ADR-0047, built into dist) is at /ui on the
// node's own listener, which is on localhost by default (ADR-0005 point 4); it
// talks to the node's /v1 API with the session cookie it gets by signing in
// with the operator token. The user UI (ADR-0162, built into me-dist) is at
// /me on the user listener only; it talks to the user API beside it, with the
// cookie a person gets by signing in with a code from their chat.
//
// The page loads nothing from anywhere but pao: its content security policy
// allows only pao's own scripts, styles and API, and no page may frame it.
package webui

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
)

//go:embed all:dist
var dist embed.FS

// meDist is the user UI's build, served at /me on the user listener only
// (ADR-0162), never on the admin one.
//
//go:embed all:me-dist
var meDist embed.FS

// MePrefix is where the user UI is served, on its own listener.
const MePrefix = "/me/"

// MeHandler serves the user UI's page and files at MePrefix. It holds no API
// and no session: the user API, beside it, does.
func MeHandler() http.Handler {
	files, err := fs.Sub(meDist, "me-dist")
	if err != nil {
		panic(err)
	}
	static := http.StripPrefix(strings.TrimSuffix(MePrefix, "/"), http.FileServer(http.FS(files)))
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+MePrefix+"assets/", func(w http.ResponseWriter, r *http.Request) {
		// file names carry their content's hash, so a file never changes
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET "+MePrefix+"{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		static.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webauth.SecurityHeaders(w)
		mux.ServeHTTP(w, r)
	})
}

// Prefix is where the UI is served.
const Prefix = "/ui/"

// CookieName is the session cookie.
const CookieName = "pao_ui"

// failDelay is how long a failed sign-in waits before it is answered.
var failDelay = time.Second

// NewSessions creates a dedicated operator store.
func NewSessions(ttl time.Duration, secure bool) *webauth.Sessions {
	return webauth.NewSessions(webauth.Config{CookieName: CookieName, TTL: ttl, ForceSecure: secure})
}

// Handler serves the UI and its sign-in at Prefix. token is the node's
// operator token.
func Handler(sessions *webauth.Sessions, token string) http.Handler {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	static := http.StripPrefix(strings.TrimSuffix(Prefix, "/"), http.FileServer(http.FS(files)))
	want := []byte(token)

	mux := http.NewServeMux()
	sessionAction := func(action http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if !webauth.FromUI(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if !sessions.Authorized(r) {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			action(w, r)
		}
	}
	mux.HandleFunc("GET "+Prefix+"api/sessions", sessionAction(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sessions.List())
	}))
	mux.HandleFunc("DELETE "+Prefix+"api/sessions/{id}", sessionAction(func(w http.ResponseWriter, r *http.Request) {
		if !sessions.Revoke(r.PathValue("id")) {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("DELETE "+Prefix+"api/sessions", sessionAction(func(w http.ResponseWriter, r *http.Request) {
		sessions.RevokeSubject("operator")
		sessions.SignOut(w, r)
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST "+Prefix+"api/login", func(w http.ResponseWriter, r *http.Request) {
		if !webauth.FromUI(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var body struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "the body must be {\"token\": ...}")
			return
		}
		if len(want) == 0 || subtle.ConstantTimeCompare([]byte(body.Token), want) != 1 {
			// a guess costs time; the token is 256 bits all the same
			time.Sleep(failDelay)
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		err := sessions.SignIn(w, r, "operator")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not start a session")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST "+Prefix+"api/logout", func(w http.ResponseWriter, r *http.Request) {
		if !webauth.FromUI(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		sessions.SignOut(w, r)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET "+Prefix+"api/session", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := sessions.Lookup(r); !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET "+Prefix+"assets/", func(w http.ResponseWriter, r *http.Request) {
		// file names carry their content's hash, so a file never changes
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET "+Prefix+"{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		static.ServeHTTP(w, r)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webauth.SecurityHeaders(w)
		if r.URL.Path == strings.TrimSuffix(Prefix, "/") {
			http.Redirect(w, r, Prefix, http.StatusFound)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
