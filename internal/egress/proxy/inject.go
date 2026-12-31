package proxy

import (
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
)

// injector proxies the agent's requests for host on to the real host, with
// the secret whose placeholder a request carries filled into its headers and URL path.
// Each request's value is resolved for it alone, put in only if the agent
// carries one of the secret's tags at that moment, and overwritten once the
// response is passed on (ADR-0109).
func (d *Driver) injector(r *run, host string) (http.Handler, *http.Transport) {
	transport := &http.Transport{
		DialContext: func(ctx contextT, _, _ string) (net.Conn, error) {
			return d.dial(ctx, r, net.JoinHostPort(host, "443"), false)
		},
		TLSClientConfig:    &tls.Config{RootCAs: d.UpstreamRoots, ServerName: host, MinVersion: tls.VersionTLS12},
		DisableCompression: true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if foreign(req, r, host) {
			metrics.EgressRefused.Inc(refusedPlaceholder)
			d.log().Warn("egress: refused another host's placeholder", "agent", r.agent, "host", host)
			http.Error(w, "this placeholder is not for this host", http.StatusForbidden)
			return
		}
		var pairs []pair
		done := map[string]bool{}
		for _, held := range r.inject[host] {
			if done[held.placeholder] || !carries(req, held.placeholder) {
				continue
			}
			done[held.placeholder] = true
			ru, why := d.pick(r, host, held.placeholder)
			if ru == nil {
				metrics.EgressRefused.Inc(refusedPlaceholder)
				d.log().Warn("egress: refused a placeholder", "agent", r.agent, "run", r.id, "host", host, "why", why)
				http.Error(w, why, http.StatusForbidden)
				clearPairs(pairs)
				return
			}
			value, err := d.Secrets.Resolve(ru.secret)
			if err == nil {
				value, err = headerValue(value)
			}
			if err != nil {
				d.log().Warn("egress: a secret could not be resolved", "agent", r.agent, "host", host, "secret", ru.secret, "err", err)
				http.Error(w, "secret "+ru.secret+" could not be resolved", http.StatusBadGateway)
				clearPairs(pairs)
				return
			}
			pairs = append(pairs, pair{value: value, placeholder: []byte(ru.placeholder), secret: ru.secret})
		}
		defer clearPairs(pairs)
		metrics.EgressSubstitutions.Add(float64(len(pairs)))
		// Only path substitutions add a second possible spelling of an echo.
		// Account for each secret once, even when both placements are used.
		var pathPairs []pathPair
		var escaped []pair
		for _, p := range pairs {
			if !strings.Contains(req.URL.Path, string(p.placeholder)) {
				continue
			}
			wire := url.PathEscape(string(p.value))
			pathPairs = append(pathPairs, pathPair{p, wire})
			if wire != string(p.value) {
				escaped = append(escaped, pair{value: []byte(wire), placeholder: p.placeholder})
			}
		}
		defer clearPairs(escaped)
		echoes := append(escaped, pairs...)
		rp := &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.Out.URL.Scheme = "https"
				pr.Out.URL.Host = host
				pr.Out.Host = host
				fillPath(pr.Out.URL, pathPairs)
				for _, p := range pairs {
					fill(pr.Out.Header, p)
				}
				// An echo can be scrubbed only from a body that can be read.
				pr.Out.Header.Set("Accept-Encoding", "identity")
			},
			Transport: transport,
			ModifyResponse: func(resp *http.Response) error {
				if d.Answered != nil {
					for _, p := range pairs {
						d.Answered(Answer{
							Agent: r.agent, Secret: p.secret, Host: host,
							Method: req.Method, Path: req.URL.Path,
							Status:      resp.StatusCode,
							FormRefused: formRefused(req, string(p.placeholder), resp),
						})
					}
				}
				return scrub(resp, echoes)
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				if errors.Is(err, errBlocked) {
					metrics.EgressRefused.Inc(refusedHost)
					w.WriteHeader(http.StatusForbidden)
					return
				}
				// Transport errors can include the outgoing request target.
				if len(pathPairs) > 0 {
					d.log().Warn("egress: upstream failed", "agent", r.agent, "host", host)
				} else {
					d.log().Warn("egress: upstream failed", "agent", r.agent, "host", host, "err", err)
				}
				w.WriteHeader(http.StatusBadGateway)
			},
			ErrorLog: discardLog,
		}
		rp.ServeHTTP(w, req)
	}), transport
}

// Answer is one response to a call a secret was filled into.
type Answer struct {
	Agent, Secret, Host string
	// Method and Path are the agent's request's, with the placeholder if the
	// path carries one and never the query, so a refusal can be traced.
	Method, Path string
	Status       int
	// FormRefused says the host answered 401 with a challenge that does not
	// offer the scheme the secret was sent in: it refused the form, such as
	// a token sent as Bearer to github.com's Git endpoint, which takes only
	// Basic, and did not judge the secret (#1059).
	FormRefused bool
}

// formRefused reports whether resp is a 401 whose challenges name none of
// the scheme of the Authorization header that carries ph. A secret sent
// elsewhere, or a 401 with no challenge, was judged.
func formRefused(req *http.Request, ph string, resp *http.Response) bool {
	if resp.StatusCode != http.StatusUnauthorized {
		return false
	}
	challenges := resp.Header.Values("WWW-Authenticate")
	if len(challenges) == 0 {
		return false
	}
	scheme := ""
	for _, v := range req.Header.Values("Authorization") {
		dec, _ := basic(v)
		if strings.Contains(v, ph) || strings.Contains(dec, ph) {
			scheme, _, _ = strings.Cut(strings.TrimSpace(v), " ")
			break
		}
	}
	if scheme == "" {
		return false
	}
	for _, v := range challenges {
		if slices.ContainsFunc(schemes(v), func(s string) bool { return strings.EqualFold(s, scheme) }) {
			return false
		}
	}
	return true
}

// schemes is the auth schemes a WWW-Authenticate value offers (RFC 9110
// section 11.6.1). The value is split at commas outside quoted strings; an
// element that begins with a token followed by "=" is a parameter of the
// challenge before it, and any other element begins a challenge whose scheme
// is its leading token. A scheme named inside a quoted parameter, such as a
// realm, is not offered.
func schemes(v string) []string {
	var out []string
	for _, el := range splitOutsideQuotes(v) {
		el = strings.TrimLeft(el, " \t")
		n := strings.IndexFunc(el, func(r rune) bool { return !isTchar(r) })
		if n < 0 {
			n = len(el)
		}
		if n == 0 {
			continue
		}
		if rest := strings.TrimLeft(el[n:], " \t"); strings.HasPrefix(rest, "=") {
			continue
		}
		out = append(out, el[:n])
	}
	return out
}

// splitOutsideQuotes splits v at commas that are not inside a quoted string,
// where a backslash escapes the next character of a quoted string.
func splitOutsideQuotes(v string) []string {
	var out []string
	start, quoted := 0, false
	for i := 0; i < len(v); i++ {
		switch c := v[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && c == ',':
			out = append(out, v[start:i])
			start = i + 1
		}
	}
	return append(out, v[start:])
}

// isTchar reports whether r may appear in an HTTP token (RFC 9110 section
// 5.6.2).
func isTchar(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("!#$%&'*+-.^_`|~", r)
}

// pick is the one secret for host that the placeholder ph stands for now:
// of the secrets sharing it, the one the agent may have put in. None, or
// more than one, is refused, with why.
func (d *Driver) pick(r *run, host, ph string) (*rule, string) {
	var given, held []*rule
	have := sync.OnceValue(func() []string {
		if d.Carries == nil {
			return nil
		}
		return d.Carries(r.agent)
	})
	for _, ru := range r.inject[host] {
		if ru.placeholder != ph {
			continue
		}
		held = append(held, ru)
		if len(ru.tags) == 0 || slices.ContainsFunc(ru.tags, func(t string) bool { return slices.Contains(have(), t) }) {
			given = append(given, ru)
		}
	}
	switch len(given) {
	case 1:
		return given[0], ""
	case 0:
		if d.Carries == nil {
			return nil, "no tag lookup is configured for secret " + names(held)
		}
		if have() == nil {
			return nil, "no authorized launch or active agent run for secret " + names(held)
		}
		return nil, "this agent does not carry a tag of secret " + names(held)
	default:
		return nil, "this agent carries tags of more than one secret for this variable: " + names(given)
	}
}

func names(rules []*rule) string {
	var out []string
	for _, ru := range rules {
		out = append(out, ru.secret)
	}
	return strings.Join(out, ", ")
}

// carries reports whether the decoded path or a header carries ph, as it is or in a Basic
// authorization's decoded user:password.
func carries(req *http.Request, ph string) bool {
	if strings.Contains(req.URL.Path, ph) {
		return true
	}
	for _, vs := range req.Header {
		for _, v := range vs {
			dec, _ := basic(v)
			if strings.Contains(v, ph) || strings.Contains(dec, ph) {
				return true
			}
		}
	}
	return false
}

func clearPairs(pairs []pair) {
	for _, p := range pairs {
		clear(p.value)
	}
}

type pathPair struct {
	pair
	wire string
}

// fillPath matches the decoded path but copies the original wire spelling
// outside each match. In particular an encoded slash must stay encoded.
// Only original input is scanned, never text inserted from a secret.
func fillPath(u *url.URL, pairs []pathPair) {
	if len(pairs) == 0 {
		return
	}
	path, raw := u.Path, u.EscapedPath()
	var decoded, encoded strings.Builder
	for len(path) > 0 {
		n := 1
		var replacement *pathPair
		for i := range pairs {
			if strings.HasPrefix(path, string(pairs[i].placeholder)) {
				replacement = &pairs[i]
				n = len(replacement.placeholder)
				break
			}
		}
		// Each decoded byte consumes one literal byte or one %XX escape.
		end := 0
		for range n {
			if raw[end] == '%' {
				end += 3
			} else {
				end++
			}
		}
		if replacement != nil {
			decoded.Write(replacement.value)
			encoded.WriteString(replacement.wire)
		} else {
			decoded.WriteByte(path[0])
			encoded.WriteString(raw[:end])
		}
		path, raw = path[n:], raw[end:]
	}
	u.Path, u.RawPath = decoded.String(), encoded.String()
}

// fill replaces the pair's placeholder with its value in every header, and in
// a Basic authorization's decoded user:password. The query and body are left alone.
func fill(h http.Header, p pair) {
	ph := string(p.placeholder)
	for k, vs := range h {
		for i, v := range vs {
			if strings.EqualFold(k, "Authorization") {
				if dec, ok := basic(v); ok && strings.Contains(dec, ph) {
					vs[i] = "Basic " + base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(dec, ph, string(p.value))))
					continue
				}
			}
			if strings.Contains(v, ph) {
				vs[i] = strings.ReplaceAll(v, ph, string(p.value))
			}
		}
	}
}

// foreign reports whether a path or header carries a placeholder that no secret for
// host is given by.
func foreign(req *http.Request, r *run, host string) bool {
	for _, ru := range r.rules {
		if !slices.Contains(ru.hosts, host) && carries(req, ru.placeholder) &&
			!slices.ContainsFunc(r.inject[host], func(o *rule) bool { return o.placeholder == ru.placeholder }) {
			return true
		}
	}
	return false
}

func basic(v string) (string, bool) {
	if len(v) < 6 || !strings.EqualFold(v[:6], "basic ") {
		return "", false
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v[6:]))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// scrub puts every secret value echoed in a response back to its placeholder,
// in the headers and in the body as it streams.
func scrub(resp *http.Response, pairs []pair) error {
	scrubHeader(resp.Header, pairs)
	if resp.Body == nil || resp.Body == http.NoBody {
		scrubHeader(resp.Trailer, pairs)
		return nil
	}
	switch enc := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding"))); enc {
	case "", "identity":
	case "gzip":
		zr, err := gzip.NewReader(resp.Body)
		if err != nil {
			return fmt.Errorf("a gzip response that does not read: %w", err)
		}
		resp.Body = &gzipBody{Reader: zr, src: resp.Body}
		resp.Header.Del("Content-Encoding")
	default:
		// Fail closed: an echo in a body that cannot be read cannot be scrubbed.
		return fmt.Errorf("a %q response cannot be checked for an echoed secret", enc)
	}
	sc := newScrubber(resp.Body, pairs)
	// Trailers arrive after the body and are passed on after it is read, so
	// they are scrubbed at its end.
	sc.atEOF = func() { scrubHeader(resp.Trailer, pairs) }
	resp.Body = sc
	resp.ContentLength = -1
	resp.Header.Del("Content-Length")
	return nil
}

// scrubHeader puts every value in h back to its placeholder. Compared as
// bytes, so checking a header makes no copy of the value.
func scrubHeader(h http.Header, pairs []pair) {
	for _, vs := range h {
		for i, v := range vs {
			for _, p := range pairs {
				if b := []byte(v); bytes.Contains(b, p.value) {
					v = string(bytes.ReplaceAll(b, p.value, p.placeholder))
				}
			}
			vs[i] = v
		}
	}
}

type gzipBody struct {
	*gzip.Reader
	src io.Closer
}

func (g *gzipBody) Close() error {
	_ = g.Reader.Close()
	return g.src.Close()
}

var discardLog = log.New(io.Discard, "", 0)

// oneConn is a listener that hands out one connection and then waits for it to
// close, so an http.Server can serve a single intercepted connection.
type oneConn struct {
	c    net.Conn
	once sync.Once
	gone sync.Once
	done chan struct{}
}

func newOneConn(c net.Conn) *oneConn { return &oneConn{c: c, done: make(chan struct{})} }

func (l *oneConn) Accept() (net.Conn, error) {
	var c net.Conn
	l.once.Do(func() { c = &notifyConn{Conn: l.c, l: l} })
	if c != nil {
		return c, nil
	}
	<-l.done
	return nil, net.ErrClosed
}

func (l *oneConn) Close() error {
	l.gone.Do(func() { close(l.done) })
	return nil
}

func (l *oneConn) Addr() net.Addr { return l.c.LocalAddr() }

type notifyConn struct {
	net.Conn
	l *oneConn
}

func (n *notifyConn) Close() error {
	err := n.Conn.Close()
	_ = n.l.Close()
	return err
}
