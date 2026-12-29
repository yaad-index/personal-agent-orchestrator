package builtin

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

const module = "github.com/yaad-index/personal-agent-orchestrator/"

// root is the repository's root, three levels above this package.
func root(t *testing.T) string {
	t.Helper()
	r, err := filepath.Abs(filepath.Join("..", "..", ".."))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(r, "go.mod"))
	require.NoError(t, err, "the repository root holds go.mod")
	return r
}

// adapterDir reports whether rel, a slash path from the root, is inside an
// adapter's own package: a package under internal/backend other than this
// one.
func adapterDir(rel string) bool {
	rest, ok := strings.CutPrefix(rel, "internal/backend/")
	if !ok {
		return false
	}
	pkg, _, nested := strings.Cut(rest, "/")
	return nested && pkg != "builtin"
}

// names are every name by which a backend in this build is chosen: its
// backend name, its transcript and context-reader formats, and its account
// readers'.
func names(table backend.Table) map[string]bool {
	out := map[string]bool{}
	for name := range table {
		out[name] = true
	}
	for f := range table.TranscriptReaders() {
		out[f] = true
	}
	for f := range table.ContextReaders() {
		out[f] = true
	}
	for m := range table.Meters() {
		out[m] = true
	}
	return out
}

// TestOnlyTheAdapterAndTheTableNameABackend is ADR-0077's invariant: outside
// an adapter's own package, only this package imports an adapter, and no code
// that is built gives a backend's name, format or reader as a string. Tests may
// use a backend as a fixture; they are not built into pao.
func TestOnlyTheAdapterAndTheTableNameABackend(t *testing.T) {
	r := root(t)
	table := Table()
	chosen := names(table)
	// Commands embedded in longer operator messages escaped the exact
	// literal check. They too belong to the adapter (ADR-0122 point 2).
	var renewalCommands []string
	for _, meter := range table.Meters() {
		if login := meter.Login; login != nil && login.RenewCommand != "" {
			renewalCommands = append(renewalCommands, login.RenewCommand)
		}
	}
	require.NotEmpty(t, chosen)
	var files int
	require.NoError(t, filepath.WalkDir(r, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(strings.TrimPrefix(path, r+string(filepath.Separator)))
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || adapterDir(rel) {
			return nil
		}
		files++
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		require.NoError(t, err, rel)
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if sub, ok := strings.CutPrefix(p, module+"internal/backend/"); ok && sub != "builtin" && rel != "internal/backend/builtin/builtin.go" {
				t.Errorf("%s imports the adapter %s: reach it through the backend table", rel, sub)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				for _, command := range renewalCommands {
					if strings.Contains(s, command) {
						t.Errorf("%s embeds %q: take renewal instructions from the account reader", rel, command)
					}
				}
				if chosen[s] {
					t.Errorf("%s names the backend %q: take it from the table or the profile", rel, s)
				}
			}
			return true
		})
		return nil
	}))
	assert.Greater(t, files, 100, "the walk reached the code")
}

// harnesses are the words that name a harness this build brings, or its
// maker, in any case. The transcription API's provider is not among them: it
// names a speech endpoint, not a harness.
var harnesses = regexp.MustCompile(`(?i)claude|codex|anthropic`)

// harnessPackage reports whether rel, a slash path from the root, is in one of
// the packages that may know a harness: an adapter's own or this table.
func harnessPackage(rel string) bool {
	for _, pkg := range []string{"internal/backend/codex/", "internal/backend/claudecode/", "internal/backend/builtin/"} {
		if strings.HasPrefix(rel, pkg) {
			return true
		}
	}
	return false
}

// TestOnlyTheAdapterPackagesNameAHarness is AGENTS.md's convention, wider than
// ADR-0077's: no code built into pao outside the adapters' packages and this
// table names a harness at all, in an identifier, a string, a path or a
// comment. What one harness does is its adapter's to say.
func TestOnlyTheAdapterPackagesNameAHarness(t *testing.T) {
	for name := range Table() {
		assert.Regexp(t, harnesses, name, "the harness words cover every backend in the table")
	}
	r := root(t)
	var files int
	require.NoError(t, filepath.WalkDir(r, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(strings.TrimPrefix(path, r+string(filepath.Separator)))
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || harnessPackage(rel) {
			return nil
		}
		files++
		b, err := os.ReadFile(path)
		require.NoError(t, err, rel)
		for i, line := range strings.Split(string(b), "\n") {
			if w := harnesses.FindString(line); w != "" {
				t.Errorf("%s:%d names the harness %q: move it behind the adapter", rel, i+1, w)
			}
		}
		return nil
	}))
	assert.Greater(t, files, 100, "the walk reached the code")
}

// TestHarnessPackagesAreTheAdaptersAndTheTable pins which packages the scan
// above lets name a harness.
func TestHarnessPackagesAreTheAdaptersAndTheTable(t *testing.T) {
	assert.True(t, harnessPackage("internal/backend/codex/adapter.go"))
	assert.True(t, harnessPackage("internal/backend/claudecode/parts.go"))
	assert.True(t, harnessPackage("internal/backend/builtin/builtin.go"))
	assert.False(t, harnessPackage("internal/backend/parts.go"))
	assert.False(t, harnessPackage("internal/backend/codexy/x.go"))
	assert.False(t, harnessPackage("internal/config/agents.go"))
	assert.False(t, harnessPackage("internal/prompt/input.go"))
}

// TestTheUINamesNoBackend holds the UI to the same: what it shows of a
// backend comes from the node.
func TestTheUINamesNoBackend(t *testing.T) {
	src := filepath.Join(root(t), "ui", "src")
	var quoted []*regexp.Regexp
	for name := range names(Table()) {
		quoted = append(quoted, regexp.MustCompile("[\"'`]"+regexp.QuoteMeta(name)+"[\"'`]"))
	}
	var files int
	require.NoError(t, filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		source := strings.HasSuffix(path, ".ts") || strings.HasSuffix(path, ".svelte")
		if err != nil || d.IsDir() || !source || strings.HasSuffix(path, ".test.ts") {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, q := range quoted {
			if loc := q.Find(b); loc != nil {
				t.Errorf("%s names the backend %s", path, loc)
			}
		}
		return nil
	}))
	assert.Positive(t, files, "the walk reached the UI")
}

func TestHookNeedsAnExplicitBackendWithBothRuntimes(t *testing.T) {
	for name := range Table() {
		_, ok := Table().Hooker(name)
		require.True(t, ok)
	}
	_, ok := Table().Hooker("")
	assert.False(t, ok, "ADR-0077: do not guess a legacy hook format")
}
