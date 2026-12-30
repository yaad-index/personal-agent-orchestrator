package egresstest

import (
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// upstream is one TLS server standing in for every .test host, under its own
// root. It records the credential each request arrived with and echoes it.
type upstream struct {
	addr     string
	roots    *x509.CertPool
	rootFile string
	rootName string

	mu   sync.Mutex
	seen string
}

type result struct {
	status  int
	seen    string
	body    string
	header  string
	trailer string
	tls     *tls.ConnectionState
}

// StartTLS serves a custom handler on loopback with a certificate for a.test.
// Give the returned address to the test driver's dialer and the roots only
// to the driver. The client must trust the proxy through its own bundle.
func StartTLS(t *testing.T, handler http.Handler) (string, *x509.CertPool) {
	t.Helper()
	u := startUpstream(t, handler)
	return u.addr, u.roots
}

// TunnelTLS returns a loopback upstream and the test root for its client.
func TunnelTLS(t *testing.T, host string, handler http.Handler) (addr, rootFile string) {
	t.Helper()
	u := startUpstream(t, handler, host)
	return u.addr, u.rootFile
}

func startUpstream(t *testing.T, handler http.Handler, extraHosts ...string) *upstream {
	t.Helper()
	u := &upstream{rootName: "egresstest upstream root"}
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: u.rootName},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	require.NoError(t, err)
	root, err := x509.ParseCertificate(rootDER)
	require.NoError(t, err)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "upstream"},
		DNSNames:  []string{"a.test", "a2.test", "b.test", "pass.test", "other.test", "x.test", "anywhere.test"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafTmpl.DNSNames = append(leafTmpl.DNSNames, extraHosts...)
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, root, &leafKey.PublicKey, rootKey)
	require.NoError(t, err)

	u.roots = x509.NewCertPool()
	u.roots.AddCert(root)
	u.rootFile = filepath.Join(t.TempDir(), "roots.pem")
	require.NoError(t, os.WriteFile(u.rootFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER}), 0o600))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	u.addr = ln.Addr().String()
	if handler == nil {
		handler = http.HandlerFunc(u.serve)
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}}, MinVersion: tls.VersionTLS12},
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	return u
}

func (u *upstream) serve(w http.ResponseWriter, r *http.Request) {
	cred := r.Header.Get("Authorization")
	if cred == "" {
		cred = r.Header.Get("X-Api-Key")
	}
	bot := strings.HasPrefix(r.URL.Path, "/bot")
	if bot {
		cred = strings.TrimSpace(r.RequestURI + " " + cred)
	}
	u.mu.Lock()
	u.seen = cred
	u.mu.Unlock()
	if r.URL.Path == "/bot"+ValueA+"/getMe" {
		_, _ = io.WriteString(w, `{"ok":true}`)
		return
	}
	if bot {
		w.Header().Set("X-Echo", r.RequestURI)
		w.Header().Set("Trailer", "X-Echo-Trailer")
		_, _ = io.WriteString(w, r.URL.Path+" "+r.RequestURI)
		w.Header().Set("X-Echo-Trailer", r.RequestURI)
		return
	}
	switch r.URL.Path {
	case "/echo":
		w.Header().Set("X-Echo", cred)
		_, _ = io.WriteString(w, "you sent: "+cred+"\n")
	case "/gzip":
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		_, _ = io.WriteString(zw, "you sent: "+cred+"\n")
		_ = zw.Close()
	case "/split":
		f, _ := w.(http.Flusher)
		half := len(cred) / 2
		_, _ = io.WriteString(w, "you sent: "+cred[:half])
		if f != nil {
			f.Flush()
		}
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(w, cred[half:]+"\n")
	case "/trailer":
		w.Header().Set("Trailer", "X-Echo-Trailer")
		_, _ = io.WriteString(w, "body\n")
		w.Header().Set("X-Echo-Trailer", cred)
	case "/git/info/refs":
		// As github.com's Git endpoint: a token is taken only as Basic, and
		// any other form is refused with a Basic challenge (#1059).
		if !strings.HasPrefix(cred, "Basic ") {
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "refs\n")
	case "/realm-names-bearer":
		// A Basic-only challenge whose realm names another scheme, which
		// is not offered.
		w.Header().Set("WWW-Authenticate", `Basic realm="GitHub, Bearer unavailable"`)
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
	case "/basic-and-bearer":
		// A genuine second challenge offers Bearer too.
		w.Header().Set("WWW-Authenticate", `Basic realm="GitHub", Bearer`)
		http.Error(w, "token expired", http.StatusUnauthorized)
	case "/refuse":
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "token expired", http.StatusUnauthorized)
	case "/brotli":
		w.Header().Set("Content-Encoding", "br")
		_, _ = io.WriteString(w, "unreadable-body "+cred)
	default:
		http.NotFound(w, r)
	}
}

// get sends one request with one header set and reports what the upstream saw
// and what came back to the agent.
func (u *upstream) get(t *testing.T, c *http.Client, url, header, value string) result {
	t.Helper()
	u.mu.Lock()
	u.seen = ""
	u.mu.Unlock()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	require.NoError(t, err)
	req.Header.Set(header, value)
	resp, err := c.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	u.mu.Lock()
	defer u.mu.Unlock()
	return result{status: resp.StatusCode, seen: u.seen, body: string(body), header: resp.Header.Get("X-Echo"), trailer: resp.Trailer.Get("X-Echo-Trailer"), tls: resp.TLS}
}
