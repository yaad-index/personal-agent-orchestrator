package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"strings"
)

// latestRelease redirects to the page of the newest published release.
const latestRelease = "https://github.com/yaad-index/personal-agent-orchestrator/releases/latest"

// Check refuses a tag that is not a pao release this node could install: one
// that is not named pao-vMAJOR.MINOR.PATCH, or a platform no release is built
// for. It fetches nothing.
func Check(tag string) error {
	_, err := assetName(tag, runtime.GOOS, runtime.GOARCH)
	return err
}

// Latest is the tag of the newest published pao release, read from where the
// release page for "latest" redirects, so the version installed is the one
// named to whoever approves it, not whatever is newest when it is fetched.
func Latest(ctx context.Context) (string, error) {
	return latest(ctx, releaseClient())
}

func latest(ctx context.Context, client *http.Client) (string, error) {
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestRelease, nil)
	if err != nil {
		return "", err
	}
	res, err := c.Do(req)
	if err != nil {
		return "", err
	}
	_ = res.Body.Close()
	if res.StatusCode < 300 || res.StatusCode > 399 {
		return "", fmt.Errorf("find the latest release: %s", res.Status)
	}
	to, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		return "", fmt.Errorf("find the latest release: %w", err)
	}
	dir, tag := path.Split(to.Path)
	if !strings.HasSuffix(dir, "/releases/tag/") {
		return "", errors.New("find the latest release: no release is published")
	}
	if !releaseTag.MatchString(tag) {
		return "", fmt.Errorf("find the latest release: %q is not a pao release tag", tag)
	}
	return tag, nil
}
