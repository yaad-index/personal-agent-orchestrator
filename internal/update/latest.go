package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"strconv"
	"strings"
)

// latestRelease redirects to the page of the newest published release.
const latestRelease = "https://github.com/yaad-index/personal-agent-orchestrator/releases/latest"

// Check refuses a tag that is not a pao release this node could install: one
// that is not named pao-vMAJOR.MINOR.PATCH, one from before FirstSupervised,
// which would neither say it serves nor report the update, or a platform no
// release is built for. It fetches nothing.
func Check(tag string) error {
	if _, err := assetName(tag, runtime.GOOS, runtime.GOARCH); err != nil {
		return err
	}
	if older(tag, FirstSupervised) {
		return fmt.Errorf("%s is older than %s, the first release that reports an update it was installed by; it cannot be installed this way", tag, FirstSupervised)
	}
	return nil
}

// older says release tag a comes before release tag b; both must match
// releaseTag.
func older(a, b string) bool {
	x, y := releaseTag.FindStringSubmatch(a), releaseTag.FindStringSubmatch(b)
	for i := 1; i <= 3; i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m < n
		}
	}
	return false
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
		return "", fmt.Errorf("find the latest release: HTTP %d", res.StatusCode)
	}
	to, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		return "", errors.New("find the latest release: invalid redirect")
	}
	dir, tag := path.Split(to.Path)
	if !strings.HasSuffix(dir, "/releases/tag/") {
		return "", errors.New("find the latest release: no release is published")
	}
	if !releaseTag.MatchString(tag) {
		return "", errors.New("find the latest release: invalid release tag")
	}
	return tag, nil
}

// Newer reports whether release tag a is a later version than b. Both must be
// pao release tags.
func Newer(a, b string) (bool, error) {
	for _, t := range []string{a, b} {
		if !releaseTag.MatchString(t) {
			return false, fmt.Errorf("invalid pao release tag %q", t)
		}
	}
	return older(b, a), nil
}
