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
	"slices"
	"strings"
	"sync"
)

// injector proxies the agent's requests for host on to the real host, with
// the secret whose placeholder a request carries filled into its headers.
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
		if foreign(req.Header, r, host) {
			d.log().Warn("egress: refused another host's placeholder", "agent", r.agent, "host", host)
			http.Error(w, "this placeholder is not for this host", http.StatusForbidden)
			return
		}
		var pairs []pair
		done := map[string]bool{}
		for _, held := range r.inject[host] {
			if done[held.placeholder] || !carries(req.Header, held.placeholder) {
				continue
			}
			done[held.placeholder] = true
			ru, why := d.pick(r, host, held.placeholder)
			if ru == nil {
				d.log().Warn("egress: refused a placeholder", "agent", r.agent, "host", host, "why", why)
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
		rp := &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.Out.URL.Scheme = "https"
				pr.Out.URL.Host = host
				pr.Out.Host = host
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
						d.Answered(r.agent, p.secret, host, resp.StatusCode)
					}
				}
				return scrub(resp, pairs)
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				if errors.Is(err, errBlocked) {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				d.log().Warn("egress: upstream failed", "agent", r.agent, "host", host, "err", err)
				w.WriteHeader(http.StatusBadGateway)
			},
			ErrorLog: discardLog,
		}
		rp.ServeHTTP(w, req)
	}), transport
}

// pick is the one secret for host that the placeholder ph stands for now:
// of the secrets sharing it, the one the agent may have put in. None, or
// more than one, is refused, with why.
func (d *Driver) pick(r *run, host, ph string) (*rule, string) {
	var given, held []*rule
	for _, ru := range r.inject[host] {
		if ru.placeholder != ph {
			continue
		}
		held = append(held, ru)
		if d.mayResolve(r.agent, ru) {
			given = append(given, ru)
		}
	}
	switch len(given) {
	case 1:
		return given[0], ""
	case 0:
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

// mayResolve reports whether agent may have ru's secret put in now: the
// secret lists no tags, or the agent carries one of them, read afresh.
func (d *Driver) mayResolve(agent string, ru *rule) bool {
	if len(ru.tags) == 0 {
		return true
	}
	if d.Carries == nil {
		return false
	}
	have := d.Carries(agent)
	return slices.ContainsFunc(ru.tags, func(t string) bool { return slices.Contains(have, t) })
}

// carries reports whether a header carries ph, as it is or in a Basic
// authorization's decoded user:password.
func carries(h http.Header, ph string) bool {
	for _, vs := range h {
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

// fill replaces the pair's placeholder with its value in every header, and in
// a Basic authorization's decoded user:password. Only headers are filled: a
// placeholder in the URL or the body goes out as it is.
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

// foreign reports whether a header carries a placeholder that no secret for
// host is given by.
func foreign(h http.Header, r *run, host string) bool {
	for _, ru := range r.rules {
		if !slices.Contains(ru.hosts, host) && carries(h, ru.placeholder) &&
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
