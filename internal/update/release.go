// Package update stages and installs a specific pao release (ADR-0137).
// Authorization belongs to the caller; Supervisor is the process supervision
// a node updating its own build runs under.
package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	releases    = "https://github.com/yaad-index/personal-agent-orchestrator/releases/download/"
	maxManifest = 64 << 10
	maxBinary   = 256 << 20
)

// ErrChecksum marks a download that does not match its release's SHA256SUMS.
var ErrChecksum = errors.New("checksum mismatch")

// ValidTag reports whether tag names a pao release (pao-vMAJOR.MINOR.PATCH).
func ValidTag(tag string) bool { return releaseTag.MatchString(tag) }

var releaseTag = regexp.MustCompile(`^pao-v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func assetName(tag, platform, arch string) (string, error) {
	if !releaseTag.MatchString(tag) {
		return "", fmt.Errorf("invalid pao release tag %q", tag)
	}
	if platform != "linux" || (arch != "amd64" && arch != "arm64") {
		return "", fmt.Errorf("no pao release for %s/%s", platform, arch)
	}
	return "pao_" + strings.TrimPrefix(tag, "pao-v") + "_" + platform + "_" + arch, nil
}

func fetch(ctx context.Context, client *http.Client, source string, dst io.Writer, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return errors.New("invalid release download address")
	}
	res, err := client.Do(req)
	if err != nil {
		// A redirect may carry a signed download URL. Keep the transport
		// failure without including that URL in the update record or logs.
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			return fmt.Errorf("download %s: %w", req.URL.Hostname(), requestErr.Err)
		}
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", req.URL.Hostname(), http.StatusText(res.StatusCode))
	}
	n, err := io.Copy(dst, io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if n == 0 || n > limit {
		return fmt.Errorf("invalid release asset size for %s", req.URL.Hostname())
	}
	return nil
}

// Match one exact filename in the sha256sum output produced by release-please.
func checksum(manifest, asset string) (string, error) {
	var want string
	lines := bufio.NewScanner(strings.NewReader(manifest))
	for lines.Scan() {
		hash, name, ok := strings.Cut(lines.Text(), "  ")
		if !ok || name != asset {
			continue
		}
		if _, err := hex.DecodeString(hash); err != nil || len(hash) != 2*sha256.Size || want != "" {
			return "", fmt.Errorf("invalid or duplicate checksum for %s", asset)
		}
		want = hash
	}
	if err := lines.Err(); err != nil {
		return "", err
	}
	if want == "" {
		return "", fmt.Errorf("no checksum for %s", asset)
	}
	return want, nil
}

func download(ctx context.Context, client *http.Client, tag, path string, mode os.FileMode) error {
	asset, err := assetName(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	base := releases + tag + "/"
	var manifest strings.Builder
	if err := fetch(ctx, client, base+"SHA256SUMS", &manifest, maxManifest); err != nil {
		return err
	}
	want, err := checksum(manifest.String(), asset)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = fetch(ctx, client, base+asset, io.MultiWriter(f, h), maxBinary)
	if err == nil && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), want) {
		err = fmt.Errorf("%w for %s", ErrChecksum, asset)
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func releaseClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return errors.New("refused release redirect")
		}
		return nil
	}}
}
