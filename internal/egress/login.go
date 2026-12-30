package egress

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/egress/proxy"
)

// AccountLogins puts an account's long-lived login token into its agents'
// calls at pao's egress proxy, each agent holding only a placeholder, and
// keeps every other credential out of their view (ADR-0111).
type AccountLogins struct {
	Loader config.Loader
	Config config.Orchestrator
	// Home is the node user's home, which every agent's backend sees its own
	// files in.
	Home string
}

// login is the backend's way of taking p's account's login, and the
// account's, when the account has one.
func (l AccountLogins) login(p core.Profile) (*backend.Login, config.AccountLogin, bool) {
	al, ok := l.Config.AccountLogin(p.Account)
	if !ok {
		return nil, config.AccountLogin{}, false
	}
	a, _ := l.Config.Account(p.Account)
	return l.Loader.Drivers().Meters()[a.Reader].Login, al, true
}

// rule is the inject rule that fills p's account's login into its calls to
// the backend's host, for an agent whose account's login is delivered at the
// proxy (ADR-0111 point 4). It carries no tags: drawing on the account is the
// grant.
func (l AccountLogins) rule(p core.Profile) (core.InjectRule, bool) {
	bl, al, ok := l.login(p)
	if !ok || bl == nil || al.Deliver != config.LoginProxy {
		return core.InjectRule{}, false
	}
	return core.InjectRule{Secret: al.Secret, Hosts: []string{bl.Host}, Env: bl.Env}, true
}

// Direct is how p's account's login is given to it directly (ADR-0111 point
// 3): the secret, the variable the agent reads it from, and the backend's host,
// which an unconfined agent reaches with pao out of the connection.
func (l AccountLogins) Direct(p core.Profile) (secret, env, host string, ok bool) {
	bl, al, ok := l.login(p)
	if !ok || bl == nil || al.Deliver != config.LoginDirect {
		return "", "", "", false
	}
	return al.Secret, bl.Env, bl.Host, true
}

// directHosts are the hosts an unconfined p reaches with pao out of the
// connection: its backend's, when its account's login is delivered directly.
func (l AccountLogins) directHosts(p core.Profile) []string {
	if _, _, host, ok := l.Direct(p); ok {
		return []string{host}
	}
	return nil
}

// withNoProxy is env with hosts added to the proxy's exceptions, in both the
// spellings programs read.
func withNoProxy(env, hosts []string) []string {
	if len(hosts) == 0 {
		return env
	}
	out := make([]string, 0, len(env)+2)
	seen := map[string]bool{}
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		if k == "NO_PROXY" || k == "no_proxy" {
			seen[k] = true
			if v != "" {
				v += ","
			}
			e = k + "=" + v + strings.Join(hosts, ",")
		}
		out = append(out, e)
	}
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		if !seen[k] {
			out = append(out, k+"="+strings.Join(hosts, ","))
		}
	}
	return out
}

// Check reports why p, whose account has a login, may not start: its backend
// cannot take a login at the proxy, or its view holds another credential
// (ADR-0111 points 2 and 5). It reports whether p's account has a login.
func (l AccountLogins) Check(p core.Profile) (bool, error) {
	if _, _, ok := l.login(p); !ok {
		return false, nil
	}
	k, ok := l.Loader.Drivers()[p.Backend].(backend.LoginKeeper)
	if !ok {
		return true, fmt.Errorf("account %q has a login token, which backend %q cannot be given at pao's proxy", p.Account, p.Backend)
	}
	if err := k.CheckLogin(l.Home, p.Workdir); err != nil {
		return true, fmt.Errorf("account %q's agents are given its login token, so none may hold another credential: %w", p.Account, err)
	}
	// What the launch unsets is what the agent inherits; a variable its own
	// command names would be set after, so the command may name none.
	for _, v := range k.LoginScrub() {
		if regexp.MustCompile(`(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(v) + `($|[^A-Za-z0-9_])`).MatchString(p.Startup.Command) {
			return true, fmt.Errorf("account %q's agents are given its login token, so none may hold another credential: agent %q's startup command names %s, which would outrank it", p.Account, p.Name, v)
		}
	}
	return true, nil
}

// refusals tells each operator, privately, when a host refuses a secret pao
// put into a call (HTTP 401): an expired account login or a revoked key, seen
// at the boundary rather than guessed (ADR-0111 point 6). It tells once per
// secret, and again once a call with it is answered otherwise. A 401 that
// refused only the form the secret was sent in is logged and told to no one
// (#1059).
type refusals struct {
	loader config.Loader
	o      config.Orchestrator
	tell   func(kind, text string)

	mu      sync.Mutex
	refused map[string]bool
}

func (r *refusals) answered(a proxy.Answer) {
	if a.FormRefused {
		slog.Info("egress: a host refused the form a secret was sent in, not the secret", "agent", a.Agent, "secret", a.Secret, "host", a.Host, "method", a.Method, "path", a.Path, "status", a.Status)
		return
	}
	agent, secret, host, status := a.Agent, a.Secret, a.Host, a.Status
	refused := status == http.StatusUnauthorized
	r.mu.Lock()
	if r.refused == nil {
		r.refused = map[string]bool{}
	}
	was := r.refused[secret]
	switch {
	case refused && !was:
		r.refused[secret] = true
	case !refused && was && status < http.StatusBadRequest:
		delete(r.refused, secret)
	default:
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	account, login := r.loginOf(secret)
	if refused {
		slog.Warn("egress: a host refused a secret pao put in", "agent", agent, "secret", secret, "host", host, "method", a.Method, "path", a.Path, "status", status)
		if account != "" {
			r.tell(core.NoticeLoginFailed, fmt.Sprintf("Account %q's login token was refused by %s (HTTP 401), on a call of agent %s: it has expired or been revoked, and its agents' calls fail until it is replaced. %s", account, host, agent, renewal(login, secret)))
			return
		}
		r.tell(core.NoticeSecretRefused, fmt.Sprintf("Secret %q was refused by %s (HTTP 401), on a call of agent %s: it may have expired or been revoked.", secret, host, agent))
		return
	}
	slog.Info("egress: a host accepts a secret again", "secret", secret, "host", host)
	what := fmt.Sprintf("Secret %q", secret)
	if account != "" {
		what = fmt.Sprintf("Account %q's login token", account)
	}
	r.tell(core.NoticeNode, fmt.Sprintf("%s is accepted by %s again.", what, host))
}

// loginOf finds the account and its reader's login instructions, if any.
func (r *refusals) loginOf(secret string) (string, *backend.Login) {
	for _, a := range r.o.Accounts {
		if a.Login != nil && a.Login.Secret == secret {
			return a.Name, r.loader.Drivers().Meters()[a.Reader].Login
		}
	}
	return "", nil
}

// renewal is shared by the refusal and expiry notices (ADR-0111 point 6).
func renewal(login *backend.Login, secret string) string {
	lead := "Put"
	if login != nil && login.RenewCommand != "" {
		lead = "Run `" + login.RenewCommand + "`, put"
	}
	return fmt.Sprintf("%s the new token in secret %q, set the account's login issued day, and restart its agents.", lead, secret)
}

// loginWarnAhead is how long before an account login's expiry the operator is
// first told of it.
const loginWarnAhead = 30 * 24 * time.Hour

type loginNotice struct{ kind, text string }

// loginExpiries are the notices for accounts whose login token expires within
// loginWarnAhead of now, or has expired: the token carries no expiry pao can
// read back, so it is reckoned from the day it was issued and how long the
// backend's tokens last (ADR-0111 point 6).
func loginExpiries(loader config.Loader, o config.Orchestrator, now time.Time) []loginNotice {
	var out []loginNotice
	for _, a := range o.Accounts {
		if a.Login == nil {
			continue
		}
		bl := loader.Drivers().Meters()[a.Reader].Login
		issued, err := time.Parse(config.LoginIssuedLayout, a.Login.Issued)
		if bl == nil || err != nil {
			continue
		}
		ends := issued.Add(bl.Lasts)
		renew := renewal(bl, a.Login.Secret)
		switch {
		case !now.Before(ends):
			out = append(out, loginNotice{core.NoticeLoginFailed, fmt.Sprintf("Account %q's login token, issued %s, expired about %s. %s", a.Name, a.Login.Issued, ends.Format(config.LoginIssuedLayout), renew)})
		case ends.Sub(now) <= loginWarnAhead:
			out = append(out, loginNotice{core.NoticeLoginExpiring, fmt.Sprintf("Account %q's login token, issued %s, expires about %s, in %d days. %s", a.Name, a.Login.Issued, ends.Format(config.LoginIssuedLayout), int(ends.Sub(now).Hours()/24), renew)})
		}
	}
	return out
}

// WatchLoginExpiries tells the operator of each account login near or past
// its expiry at start, and once a day after, until ctx ends.
func WatchLoginExpiries(ctx context.Context, loader config.Loader, o config.Orchestrator, tell func(kind, text string), now func() time.Time) {
	for {
		for _, notice := range loginExpiries(loader, o, now()) {
			slog.Warn("an account's login token is near or past its expiry", "notice", notice.text)
			tell(notice.kind, notice.text)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}
