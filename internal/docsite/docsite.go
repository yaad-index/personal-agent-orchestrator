// Package docsite serves the documentation that is embedded in the binary
// (the docs/ folder) at /docs on the node's own listener, rendered from
// Markdown to HTML. The docs always match the version that is running, and
// are readable with no network beyond the node.
//
// The pages are public, the same as the docs in the repository, so they are
// served with no sign-in. Like the management UI they load nothing from
// anywhere but pao: the content security policy allows only pao's own
// stylesheet, and no page may frame them.
package docsite

import (
	"bytes"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// Prefix is where the docs are served.
const Prefix = "/docs/"

const policy = "default-src 'none'; style-src 'self'; img-src 'self'; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'none'"

type page struct {
	name  string // "concepts", "design/runtime-tests"; "" is the index
	title string
	src   []byte
}

// Site is the rendered docs.
type Site struct {
	pages map[string]*page
	order []*page
	md    goldmark.Markdown
}

// New reads every .md file of fsys (the docs folder) as a page.
func New(fsys fs.FS) (*Site, error) {
	s := &Site{
		pages: map[string]*page{},
		// no html.WithUnsafe: raw HTML in a page is dropped, not passed on
		md: goldmark.New(
			goldmark.WithExtensions(extension.GFM),
			goldmark.WithParserOptions(parser.WithAutoHeadingID()),
		),
	}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		src, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(p, ".md")
		if name == "README" {
			name = ""
		}
		pg := &page{name: name, title: title(src, name), src: src}
		s.pages[name] = pg
		s.order = append(s.order, pg)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.pages[""] == nil {
		return nil, fmt.Errorf("docsite: no README.md")
	}
	sort.Slice(s.order, func(i, j int) bool {
		a, b := s.order[i], s.order[j]
		if (a.name == "") != (b.name == "") {
			return a.name == ""
		}
		return a.name < b.name
	})
	return s, nil
}

// title is the first top-level heading of a page, or its name.
func title(src []byte, name string) string {
	for _, l := range strings.Split(string(src), "\n") {
		if t, ok := strings.CutPrefix(l, "# "); ok {
			return strings.TrimSpace(t)
		}
	}
	if name == "" {
		return "Documentation"
	}
	return name
}

func href(name string) string { return Prefix + name }

// Handler serves the docs at Prefix.
func (s *Site) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Prefix+"style.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write([]byte(css))
	})
	mux.HandleFunc("GET "+Prefix+"{name...}", func(w http.ResponseWriter, r *http.Request) {
		pg := s.pages[strings.TrimSuffix(r.PathValue("name"), "/")]
		if pg == nil || strings.HasSuffix(r.PathValue("name"), ".md") {
			http.NotFound(w, r)
			return
		}
		body, err := s.render(pg)
		if err != nil {
			http.Error(w, "could not render the page", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(body)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if r.URL.Path == strings.TrimSuffix(Prefix, "/") {
			http.Redirect(w, r, Prefix, http.StatusFound)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Site) render(pg *page) ([]byte, error) {
	doc := s.md.Parser().Parse(text.NewReader(pg.src))
	s.fixLinks(doc, pg)
	var content bytes.Buffer
	if err := s.md.Renderer().Render(&content, pg.src, doc); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\">"+
		"<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">"+
		"<title>%s - pao docs</title><link rel=\"stylesheet\" href=\"%sstyle.css\"></head><body>"+
		"<nav><a class=\"brand\" href=\"%s\">pao docs</a><ul>", html.EscapeString(pg.title), Prefix, Prefix)
	for _, p := range s.order {
		cur := ""
		if p == pg {
			cur = " aria-current=\"page\""
		}
		fmt.Fprintf(&b, "<li><a href=\"%s\"%s>%s</a></li>", html.EscapeString(href(p.name)), cur, html.EscapeString(p.title))
	}
	b.WriteString("</ul></nav><main>")
	b.Write(content.Bytes())
	b.WriteString("</main></body></html>\n")
	return b.Bytes(), nil
}

// fixLinks points a link to another page at that page's route. A link to
// something that is not a page here (a file of the repository, another
// folder) cannot be followed from the node, so it is shown as its text.
func (s *Site) fixLinks(doc ast.Node, pg *page) {
	var drop []*ast.Link
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		l, ok := n.(*ast.Link)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}
		u, err := url.Parse(string(l.Destination))
		if err != nil || u.Scheme != "" || u.Host != "" {
			return ast.WalkContinue, nil // an outside address, left as written
		}
		if u.Path == "" {
			return ast.WalkContinue, nil // an anchor in this page
		}
		target := path.Join(path.Dir(pg.name+".md"), u.Path)
		name := strings.TrimSuffix(target, ".md")
		if name == "README" {
			name = ""
		}
		if !strings.HasSuffix(target, ".md") || s.pages[name] == nil {
			drop = append(drop, l)
			return ast.WalkContinue, nil
		}
		dest := href(name)
		if u.Fragment != "" {
			dest += "#" + url.PathEscape(u.Fragment)
		}
		l.Destination = []byte(dest)
		return ast.WalkContinue, nil
	})
	for _, l := range drop {
		parent := l.Parent()
		for c := l.FirstChild(); c != nil; {
			next := c.NextSibling()
			l.RemoveChild(l, c)
			parent.InsertBefore(parent, l, c)
			c = next
		}
		parent.RemoveChild(parent, l)
	}
}

const css = `:root{color-scheme:light dark;--bg:#fff;--fg:#1d2127;--mute:#5b6572;--line:#d8dde3;--code:#f2f4f7;--link:#0b5fc2}
@media (prefers-color-scheme:dark){:root{--bg:#14171b;--fg:#e4e7eb;--mute:#9aa4b0;--line:#2c333b;--code:#1e2329;--link:#6cb0ff}}
*{box-sizing:border-box}
body{margin:0;display:flex;flex-wrap:wrap;background:var(--bg);color:var(--fg);font:16px/1.6 system-ui,sans-serif}
nav{flex:0 0 15rem;padding:1.5rem 1rem;border-right:1px solid var(--line)}
nav ul{list-style:none;margin:.75rem 0 0;padding:0}
nav li a{display:block;padding:.15rem 0;font-size:.9rem;text-decoration:none;color:var(--mute)}
nav a[aria-current]{color:var(--fg);font-weight:600}
.brand{font-weight:700;color:var(--fg);text-decoration:none}
main{flex:1 1 30rem;min-width:0;max-width:52rem;padding:1.5rem 2rem}
a{color:var(--link)}
code,pre{background:var(--code);border-radius:4px;font:.9em ui-monospace,monospace}
code{padding:.1em .3em}
pre{padding:.8rem 1rem;overflow-x:auto}pre code{padding:0;background:none}
table{border-collapse:collapse;display:block;overflow-x:auto}
th,td{border:1px solid var(--line);padding:.3rem .6rem;text-align:left}
blockquote{margin:1rem 0;padding:0 1rem;border-left:3px solid var(--line);color:var(--mute)}
@media (max-width:40rem){nav{flex-basis:100%;border-right:0;border-bottom:1px solid var(--line)}main{padding:1rem}}
`
