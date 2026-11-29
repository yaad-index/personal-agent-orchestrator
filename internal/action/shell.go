package action

import (
	"encoding/json"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// Command is one simple command a command line runs, split into the
// components a rule admits or refuses (ADR-0063 point 3).
type Command struct {
	// Host is the host it runs on, as the ssh destination named it; empty for
	// the node itself.
	Host string `json:"host,omitempty"`
	// User is the login user named for Host; empty when none was named.
	User string `json:"user,omitempty"`
	// Hops are the ssh connections crossed to reach Host, outermost first.
	Hops []Hop `json:"hops,omitempty"`
	// Sudo says it runs with privilege escalation, and SudoUser as whom
	// (empty for sudo's default, root).
	Sudo     bool   `json:"sudo,omitempty"`
	SudoUser string `json:"sudo_user,omitempty"`
	// Via are the wrappers it was reached through that only change how it
	// runs, outermost first, each with its own arguments.
	Via []Wrapper `json:"via,omitempty"`
	// Env are the environment assignments made for it.
	Env []Assign `json:"env,omitempty"`
	// Binary is the program as written: a name, or a path.
	Binary string `json:"binary"`
	// Script is the file an interpreter runs, when Binary is one (a shell,
	// python3, a sourced file): the code that runs is that file's.
	Script string `json:"script,omitempty"`
	// Args are its arguments after Binary (and after Script).
	Args      []string   `json:"args,omitempty"`
	Redirects []Redirect `json:"redirects,omitempty"`
}

// Hop is one ssh connection.
type Hop struct {
	Host string `json:"host"`
	User string `json:"user,omitempty"`
	Port string `json:"port,omitempty"`
	// Options are the ssh options given, each as written.
	Options []string `json:"options,omitempty"`
	// Via are the wrappers the ssh process itself runs under.
	Via []Wrapper `json:"via,omitempty"`
	// Redirects are the redirections of the ssh process itself, on the side
	// it runs from.
	Redirects []Redirect `json:"redirects,omitempty"`
}

// Wrapper is a command that runs the next one changed only in how it runs:
// under a time limit, a niceness, immune to hangups.
type Wrapper struct {
	Name string   `json:"name"`
	Args []string `json:"args,omitempty"`
}

// Assign is one NAME=value environment assignment.
type Assign struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Redirect is one redirection. Target is the file, the descriptor, or the
// data a here-document or here-string feeds.
type Redirect struct {
	FD     string `json:"fd,omitempty"`
	Op     string `json:"op"`
	Target string `json:"target"`
}

// Canonical is the command as JSON, the key an answer about it is remembered
// under: its components, never the raw line (ADR-0063 point 7).
func (c Command) Canonical() string {
	b, _ := json.Marshal(c) // a struct of strings always encodes
	return string(b)
}

// maxDepth bounds how deep one command may carry another.
const maxDepth = 8

// ParseShell splits a bash command line into the simple commands it runs.
// Every command the line could run is returned, each to be checked on its own:
// separators, pipes and subshells split a line, and a command that carries
// another (sudo, sh -c, ssh, timeout) is followed into the one it carries. A
// line whose parsed form does not fully determine what runs is refused, with
// a *Refusal saying why (ADR-0063 points 4 and 5).
func ParseShell(line string) ([]Command, error) {
	return parseLine(line, syntax.LangBash, frame{}, 0)
}

// frame is what holds for every command parsed beneath a wrapper.
type frame struct {
	host, user string
	hops       []Hop
	sudo       bool
	sudoUser   string
	via        []Wrapper
	env        []Assign
	// src is the line being parsed, for a refusal to quote from.
	src string
}

func parseLine(line string, lang syntax.LangVariant, f frame, depth int) ([]Command, error) {
	if depth > maxDepth {
		return nil, f.refuse(ClassWrapper, "", "commands nest deeper than pao follows")
	}
	f.src = line
	file, err := syntax.NewParser(syntax.Variant(lang)).Parse(strings.NewReader(line), "")
	if err != nil {
		return nil, f.refuse(ClassSyntax, "", err.Error())
	}
	var out []Command
	if err := walkStmts(file.Stmts, f, depth, &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, f.refuse(ClassSyntax, "", "the line runs no command")
	}
	return out, nil
}

func walkStmts(stmts []*syntax.Stmt, f frame, depth int, out *[]Command) error {
	for _, s := range stmts {
		if err := walkStmt(s, f, depth, out); err != nil {
			return err
		}
	}
	return nil
}

func walkStmt(s *syntax.Stmt, f frame, depth int, out *[]Command) error {
	if s.Coprocess || s.Disown {
		return f.refuse(ClassStructure, "", "a coprocess is not resolved")
	}
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		return walkCall(c, s.Redirs, f, depth, out)
	case nil:
		return f.refuse(ClassStructure, "", "a redirection with no command")
	}
	if len(s.Redirs) > 0 {
		return f.refuse(ClassStructure, "", "a redirection of a compound command is not resolved")
	}
	switch c := s.Cmd.(type) {
	case *syntax.BinaryCmd: // && || | |&
		if err := walkStmt(c.X, f, depth, out); err != nil {
			return err
		}
		return walkStmt(c.Y, f, depth, out)
	case *syntax.Subshell:
		return walkStmts(c.Stmts, f, depth, out)
	case *syntax.Block:
		return walkStmts(c.Stmts, f, depth, out)
	case *syntax.TimeClause:
		if c.Stmt == nil {
			return f.refuse(ClassStructure, "time", "time with no command")
		}
		return walkStmt(c.Stmt, f, depth, out)
	}
	return f.refuse(ClassStructure, "", "a shell construct that is not a simple command (a loop, a conditional, a function or a test)")
}

func walkCall(c *syntax.CallExpr, redirs []*syntax.Redirect, f frame, depth int, out *[]Command) error {
	if len(c.Args) == 0 {
		return f.refuse(ClassStructure, "", "a bare assignment changes the commands after it")
	}
	env := append([]Assign(nil), f.env...)
	for _, a := range c.Assigns {
		if a.Append || a.Naked || a.Index != nil || a.Array != nil || a.Name == nil {
			return f.refuse(ClassStructure, "", "an assignment that is not NAME=value")
		}
		v, err := f.word(a.Value)
		if err != nil {
			return err
		}
		env = append(env, Assign{Name: a.Name.Value, Value: v})
	}
	argv := make([]string, 0, len(c.Args))
	for _, w := range c.Args {
		v, err := f.word(w)
		if err != nil {
			return err
		}
		argv = append(argv, v)
	}
	rs, err := f.redirects(redirs)
	if err != nil {
		return err
	}
	f.env = env
	return f.call(argv, rs, depth, out)
}

// word resolves a word to its one literal value, or refuses a word whose
// value only the running shell decides.
func (f frame) word(w *syntax.Word) (string, error) {
	if w == nil {
		return "", nil
	}
	for _, p := range w.Parts {
		switch p := p.(type) {
		case *syntax.Lit:
			if k := unescapedExpansion(p.Value); k != "" {
				return "", f.refuse(ClassExpansion, f.lit(w), "an unquoted "+k+" is expanded by the shell")
			}
		case *syntax.SglQuoted:
		case *syntax.DblQuoted:
			for _, q := range p.Parts {
				if _, ok := q.(*syntax.Lit); !ok {
					return "", f.refuse(ClassExpansion, f.lit(w), "a value the shell substitutes when it runs")
				}
			}
		default:
			return "", f.refuse(ClassExpansion, f.lit(w), "a value the shell substitutes when it runs")
		}
	}
	var b strings.Builder
	for _, p := range w.Parts {
		switch p := p.(type) {
		case *syntax.Lit:
			b.WriteString(unescape(p.Value, ""))
		case *syntax.SglQuoted:
			if !p.Dollar {
				b.WriteString(p.Value)
				continue
			}
			// $'...' with its C-style escapes
			v, err := expand.Literal(nil, &syntax.Word{Parts: []syntax.WordPart{p}})
			if err != nil {
				return "", f.refuse(ClassExpansion, f.lit(w), err.Error())
			}
			b.WriteString(v)
		case *syntax.DblQuoted:
			for _, q := range p.Parts {
				b.WriteString(unescape(q.(*syntax.Lit).Value, "$`\"\\"))
			}
		}
	}
	return b.String(), nil
}

// unescape removes the backslashes the shell removes: before any character
// outside quotes (special empty), or before one of special inside double
// quotes. A backslash before a newline joins the lines.
func unescape(s, special string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			switch {
			case next == '\n':
				i++
				continue
			case special == "" || strings.IndexByte(special, next) >= 0:
				i++
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// unescapedExpansion names what an unquoted literal would expand, if anything:
// a glob, a brace expansion or a tilde.
func unescapedExpansion(s string) string {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++ // the next character is literal
		case '*', '?', '[', ']':
			return "glob"
		case '{', '}':
			return "brace"
		case '~':
			return "tilde"
		}
	}
	return ""
}

// lit is a word as written in the line, for a refusal to name.
func (f frame) lit(w *syntax.Word) string {
	start, end := int(w.Pos().Offset()), int(w.End().Offset())
	if start < 0 || end > len(f.src) || start > end {
		return ""
	}
	return f.src[start:end]
}

var fdPattern = regexp.MustCompile(`^[0-9]+$`)

func (f frame) redirects(rs []*syntax.Redirect) ([]Redirect, error) {
	var out []Redirect
	for _, r := range rs {
		var fd string
		if r.N != nil {
			if !fdPattern.MatchString(r.N.Value) {
				return nil, f.refuse(ClassStructure, r.N.Value, "a redirection that assigns a variable")
			}
			fd = r.N.Value
		}
		var target string
		var err error
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			target, err = f.heredoc(r.Hdoc)
		default:
			target, err = f.word(r.Word)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, Redirect{FD: fd, Op: r.Op.String(), Target: target})
	}
	return out, nil
}

// heredoc is a here-document's body, refused when the shell would expand any
// of it.
func (f frame) heredoc(w *syntax.Word) (string, error) {
	if w == nil {
		return "", nil
	}
	for _, p := range w.Parts {
		if _, ok := p.(*syntax.Lit); !ok {
			return "", f.refuse(ClassExpansion, "<<", "a here-document the shell expands")
		}
	}
	v, err := expand.Document(nil, w)
	if err != nil {
		return "", f.refuse(ClassExpansion, "<<", err.Error())
	}
	return v, nil
}

func (f frame) refuse(c Class, component, detail string) *Refusal {
	r := refuse(c, component, detail)
	r.Host = f.host
	return r
}

// emit records a command that carries no other.
func (f frame) emit(binary, script string, args []string, rs []Redirect, out *[]Command) {
	if len(args) == 0 {
		args = nil
	}
	*out = append(*out, Command{
		Host: f.host, User: f.user, Hops: f.hops,
		Sudo: f.sudo, SudoUser: f.sudoUser,
		Via: f.via, Env: f.env,
		Binary: binary, Script: script, Args: args, Redirects: rs,
	})
}
