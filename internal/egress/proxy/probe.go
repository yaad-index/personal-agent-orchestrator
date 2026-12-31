package proxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// probeTimeout bounds a secret check's test request.
const probeTimeout = 20 * time.Second

// Probe sends one test request for the secret named secret to host along the
// proxy's own outbound path: the value as the proxy resolves it, put in as a
// Bearer token on a GET of the host's root, over a connection the proxy's
// destination checks allow and verified as the proxy verifies a host it fills
// a secret in for. It returns the status the host answered and whether a 401
// refused only the Bearer form rather than judging the value (a challenge
// that offers no Bearer). It follows no redirect. The value is cleared once
// sent and never returned or logged; an error names neither it nor the
// request. A secret check makes it (ADR-0137 point 6).
func (d *Driver) Probe(ctx context.Context, secret, host string) (int, bool, error) {
	if err := CheckHost(host); err != nil {
		return 0, false, err
	}
	if d.Secrets == nil {
		return 0, false, errors.New("the egress proxy holds no secrets")
	}
	value, err := d.Secrets.Resolve(secret)
	if err == nil {
		value, err = headerValue(value)
	}
	if err != nil {
		return 0, false, fmt.Errorf("the egress proxy cannot put secret %s in: %v", secret, err)
	}
	defer clear(value)
	r := &run{agent: "pao", id: "secret-check"}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.dial(ctx, r, net.JoinHostPort(host, "443"), false)
		},
		TLSClientConfig:    &tls.Config{RootCAs: d.UpstreamRoots, ServerName: host, MinVersion: tls.VersionTLS12},
		DisableCompression: true,
		DisableKeepAlives:  true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		Timeout:       probeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return 0, false, err
	}
	auth := []byte("Bearer ")
	auth = append(auth, value...)
	defer clear(auth)
	req.Header["Authorization"] = []string{string(auth)}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errBlocked) {
			return 0, false, fmt.Errorf("%s is a destination the egress proxy blocks", host)
		}
		var ue interface{ Unwrap() error }
		if errors.As(err, &ue) && ue.Unwrap() != nil {
			// The client's error quotes the URL; give only its cause.
			err = ue.Unwrap()
		}
		return 0, false, fmt.Errorf("%s not reached: %v", host, err)
	}
	_ = resp.Body.Close()
	d.log().Info("egress: secret check", "secret", secret, "host", host, "status", resp.StatusCode)
	return resp.StatusCode, bearerRefused(resp), nil
}

// bearerRefused reports whether resp is a 401 whose challenges offer no Bearer
// scheme: the host refused the form, and did not judge the value.
func bearerRefused(resp *http.Response) bool {
	if resp.StatusCode != http.StatusUnauthorized {
		return false
	}
	challenges := resp.Header.Values("WWW-Authenticate")
	if len(challenges) == 0 {
		return false
	}
	for _, v := range challenges {
		for _, s := range schemes(v) {
			if strings.EqualFold(s, "Bearer") {
				return false
			}
		}
	}
	return true
}
