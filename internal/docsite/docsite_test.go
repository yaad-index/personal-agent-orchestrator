package docsite

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/docs"
)

func get(h http.Handler, p string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
	return w
}

func site(t *testing.T) http.Handler {
	t.Helper()
	s, err := New(fstest.MapFS{
		"README.md":        {Data: []byte("# Index\n\n[a](a.md) [d](design/d.md#x) [out](../SECURITY.md) [web](https://example.com)\n\n<script>alert(1)</script>\n")},
		"a.md":             {Data: []byte("# Page A\n\n[home](README.md) [up](../README.md) [d](design/d.md)\n")},
		"design/d.md":      {Data: []byte("# Design\n\n[a](../a.md) [self](#x)\n\n## X\n")},
		"design/notes.txt": {Data: []byte("not a page")},
	})
	require.NoError(t, err)
	return s.Handler()
}

func TestServesPagesAndRewritesLinks(t *testing.T) {
	h := site(t)

	w := get(h, "/docs/")
	require.Equal(t, 200, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `href="/docs/a"`)
	assert.Contains(t, body, `href="/docs/design/d#x"`)
	assert.Contains(t, body, `href="https://example.com"`)
	assert.NotContains(t, body, "SECURITY.md", "a link out of the docs is shown as text")
	assert.Contains(t, body, "out")
	assert.NotContains(t, body, "<script>alert", "raw HTML is dropped")
	assert.Contains(t, w.Header().Get("Content-Security-Policy"), "default-src 'none'")

	a := get(h, "/docs/a").Body.String()
	assert.Contains(t, a, `href="/docs/"`)
	assert.Contains(t, a, `<title>Page A - pao docs</title>`)

	d := get(h, "/docs/design/d").Body.String()
	assert.Contains(t, d, `href="/docs/a"`)
	assert.Contains(t, d, `href="#x"`)
}

func TestNotFoundAndRedirect(t *testing.T) {
	h := site(t)
	assert.Equal(t, 404, get(h, "/docs/nope").Code)
	assert.Equal(t, 404, get(h, "/docs/a.md").Code)
	assert.Equal(t, 404, get(h, "/docs/design/notes.txt").Code)
	w := get(h, "/docs")
	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "/docs/", w.Header().Get("Location"))
	assert.Equal(t, "text/css; charset=utf-8", get(h, "/docs/style.css").Header().Get("Content-Type"))
}

func TestEmbeddedDocsRender(t *testing.T) {
	s, err := New(docs.Pages)
	require.NoError(t, err)
	h := s.Handler()
	for p := range s.pages {
		assert.Equal(t, 200, get(h, "/docs/"+p).Code, p)
	}
	assert.Contains(t, get(h, "/docs/getting-started").Body.String(), "<h1")
}

var (
	idRe   = regexp.MustCompile(`<h[1-6] id="([^"]+)"`)
	hrefRe = regexp.MustCompile(`<a href="((?:/docs/[^"#]*)?#[^"]*)"`)
)

func TestHeadingsGetIDs(t *testing.T) {
	body := get(site(t), "/docs/design/d").Body.String()
	assert.Contains(t, body, `<h2 id="x">X</h2>`)
}

// Every anchor link, in the page or to another page, must have a heading
// with that id on its target.
func TestEmbeddedAnchorsResolve(t *testing.T) {
	s, err := New(docs.Pages)
	require.NoError(t, err)
	h := s.Handler()
	ids := map[string]map[string]bool{}
	bodies := map[string]string{}
	for p := range s.pages {
		b := get(h, Prefix+p).Body.String()
		bodies[p] = b
		ids[p] = map[string]bool{}
		for _, m := range idRe.FindAllStringSubmatch(b, -1) {
			ids[p][m[1]] = true
		}
	}
	checked := 0
	for p, b := range bodies {
		for _, m := range hrefRe.FindAllStringSubmatch(b, -1) {
			link := strings.ReplaceAll(m[1], "&amp;", "&")
			target, frag, _ := strings.Cut(link, "#")
			frag, err := url.PathUnescape(frag)
			require.NoError(t, err)
			name := p
			if target != "" {
				name = strings.TrimPrefix(target, Prefix)
			}
			if ids[name] == nil {
				t.Errorf("%s: link %q targets no page", p, link)
				continue
			}
			checked++
			assert.True(t, ids[name][frag], "%s: link %q has no heading id on %q", p, link, name)
		}
	}
	assert.NotZero(t, checked)
}
