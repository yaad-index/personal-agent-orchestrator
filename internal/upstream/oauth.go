package upstream

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
)

// tokenTimeout bounds one request to a provider's token endpoint.
const tokenTimeout = 30 * time.Second

// OAuthSecrets reads and writes the secrets of an upstream's OAuth credential
// (ADR-0102 point 1).
type OAuthSecrets struct {
	// ClientSecret reads the client's secret.
	ClientSecret func() (string, error)
	// RefreshToken reads the refresh token.
	RefreshToken func() (string, error)
	// SaveRefreshToken writes a refresh token the provider replaced the old one
	// with (ADR-0102 point 3).
	SaveRefreshToken func(string) error
}

// WithOAuth makes s present an access token it renews with an OAuth refresh
// token (ADR-0102 point 2), in place of a secret it presents as it is. It
// returns s.
func (s *Server) WithOAuth(sec OAuthSecrets) *Server {
	s.oauth = &sec
	return s
}

// tokenClient is the client pao asks a token endpoint with. It follows no
// redirect, so the client secret and the refresh token go to the configured
// endpoint alone.
func tokenClient() *http.Client {
	return &http.Client{
		Timeout:   tokenTimeout,
		Transport: capped{next: http.DefaultTransport, max: maxResponse},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func oauthConfig(o config.UpstreamOAuth, clientSecret string) *oauth2.Config {
	redirect := o.RedirectURL
	if redirect == "" {
		redirect = config.DefaultRedirectURL
	}
	return &oauth2.Config{
		ClientID:     o.ClientID,
		ClientSecret: clientSecret,
		Endpoint:     oauth2.Endpoint{AuthURL: o.AuthURL, TokenURL: o.TokenURL, AuthStyle: oauth2.AuthStyleInParams},
		Scopes:       o.Scopes,
		RedirectURL:  redirect,
	}
}

// replacedFor is how long a refresh token the provider replaced is still
// scrubbed: long enough for an answer in flight, and bounded, so a provider
// that replaces it at every renewal does not grow the scrub without end.
const replacedFor = time.Hour

// tokens renews an upstream's access token with its refresh token.
type tokens struct {
	name string
	save func(string) error
	// seen is told each value the provider gives, so it can be scrubbed.
	seen func(v string, until time.Time)

	mu      sync.Mutex
	src     oauth2.TokenSource
	refresh string
	// denied is the token endpoint's refusal, kept: a refused refresh token
	// stays refused until a new connection reads the secrets again.
	denied error
}

func newTokens(name string, o config.UpstreamOAuth, clientSecret, refresh string, save func(string) error, seen func(string, time.Time)) *tokens {
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, tokenClient())
	return &tokens{
		name:    name,
		save:    save,
		seen:    seen,
		src:     oauthConfig(o, clientSecret).TokenSource(ctx, &oauth2.Token{RefreshToken: refresh}),
		refresh: refresh,
	}
}

// token is an access token good for a while yet, renewed if need be.
func (t *tokens) token() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.denied != nil {
		return "", t.denied
	}
	tok, err := t.src.Token()
	if err != nil {
		return "", t.refused(err)
	}
	if tok.RefreshToken != "" && tok.RefreshToken != t.refresh {
		t.seen(tok.RefreshToken, time.Time{})
		if err := t.save(tok.RefreshToken); err != nil {
			// the old token may no longer work, so the new one must be kept first
			return "", fmt.Errorf("upstream %q could not keep the refresh token the provider replaced its old one with: %w", t.name, err)
		}
		t.seen(t.refresh, time.Now().Add(replacedFor))
		t.refresh = tok.RefreshToken
	}
	if tok.AccessToken == "" {
		return "", fmt.Errorf("upstream %q: the token endpoint gave no access token", t.name)
	}
	t.seen(tok.AccessToken, tok.Expiry)
	return tok.AccessToken, nil
}

// refused is err as a token endpoint's refusal, naming the server and how to
// renew its authorization, never the provider's whole answer.
func (t *tokens) refused(err error) error {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		code := re.ErrorCode
		if code == "" && re.Response != nil {
			code = re.Response.Status
		}
		t.denied = fmt.Errorf("upstream %q: the token endpoint refused its refresh token (%s); renew its authorization with pao upstream authorize", t.name, code)
		return t.denied
	}
	return fmt.Errorf("upstream %q could not reach its token endpoint: %w", t.name, err)
}

// Authorization is one run of the operator's authorization of an upstream
// (ADR-0102 point 4): the consent link, and what pao checks the answer with.
type Authorization struct {
	// URL is the consent link the operator opens in a browser.
	URL string

	conf            *oauth2.Config
	state, verifier string
}

// Authorize starts the operator's authorization of an upstream: an
// authorization-code flow with PKCE and a random state, asking for offline
// access so the provider gives a refresh token.
func Authorize(o config.UpstreamOAuth, clientSecret string) (Authorization, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return Authorization{}, err
	}
	a := Authorization{
		conf:     oauthConfig(o, clientSecret),
		state:    base64.RawURLEncoding.EncodeToString(b),
		verifier: oauth2.GenerateVerifier(),
	}
	a.URL = a.conf.AuthCodeURL(a.state, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"), oauth2.S256ChallengeOption(a.verifier))
	return a, nil
}

// Finish takes the address the operator's browser landed on, checks its state
// and exchanges its code for a refresh token.
func (a Authorization) Finish(ctx context.Context, landed string) (string, error) {
	u, err := url.Parse(landed)
	if err != nil {
		return "", errors.New("that is not an address")
	}
	q := u.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(a.state)) != 1 {
		return "", errors.New("the address is not the answer to this authorization: its state does not match")
	}
	if e := q.Get("error"); e != "" {
		return "", fmt.Errorf("the provider refused the authorization (%s)", e)
	}
	code := q.Get("code")
	if code == "" {
		return "", errors.New("the address holds no code")
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, tokenClient())
	tok, err := a.conf.Exchange(ctx, code, oauth2.VerifierOption(a.verifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			return "", fmt.Errorf("the token endpoint refused the code (%s)", re.ErrorCode)
		}
		return "", fmt.Errorf("could not reach the token endpoint: %w", err)
	}
	if tok.RefreshToken == "" {
		return "", errors.New("the provider gave no refresh token; revoke pao's access at the provider and authorize again")
	}
	return tok.RefreshToken, nil
}

// SaveSecretFile writes value to the secret file at path, readable by its
// owner alone, as a temporary file is made. It replaces the file whole, so a
// reader never sees half of it.
func SaveSecretFile(path, value string) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.WriteString(value + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
