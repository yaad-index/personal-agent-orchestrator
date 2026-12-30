package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// UpstreamCmd groups the commands for upstream MCP servers.
type UpstreamCmd struct {
	Authorize UpstreamAuthorizeCmd `cmd:"" help:"Grant pao access to an upstream server whose credential is an OAuth refresh token, once, in a browser."`
}

// UpstreamAuthorizeCmd runs the operator's authorization of an upstream
// (ADR-0102 point 4).
type UpstreamAuthorizeCmd struct {
	Config string `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
	Server string `arg:"" help:"The upstream server's name."`
}

// Run implements upstream authorize.
func (c UpstreamAuthorizeCmd) Run() error {
	return c.run(context.Background(), os.Stdin, os.Stdout, os.Getenv)
}

func (c UpstreamAuthorizeCmd) run(ctx context.Context, in io.Reader, out io.Writer, env func(string) string) error {
	cfg, _, err := config.LoadForStartup(c.Config)
	if err != nil {
		return err
	}
	o := cfg.Orchestrator
	i := slices.IndexFunc(o.MCPUpstreams, func(u config.MCPUpstream) bool { return u.Name == c.Server })
	if i < 0 {
		return fmt.Errorf("%s: no upstream server named %q is configured", c.Config, c.Server)
	}
	oa := o.MCPUpstreams[i].OAuth
	if oa == nil {
		return fmt.Errorf("upstream %q has no oauth credential to authorize", c.Server)
	}
	clientSecret, err := secretValue(o, oa.ClientSecret, env)
	if err != nil {
		return err
	}
	refresh, _ := o.Secret(oa.RefreshToken)

	a, err := upstream.Authorize(*oa, clientSecret)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Open this link in your browser and sign in as the account %s should act as:\n\n%s\n\n", c.Server, a.URL)
	_, _ = fmt.Fprintln(out, "Your browser then lands on an address that may not load. Paste that address here:")
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return errors.New("no address was given")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	tok, err := a.Finish(ctx, line)
	if err != nil {
		return fmt.Errorf("upstream %q: %w", c.Server, err)
	}
	if err := upstream.SaveSecretFile(refresh.File, tok); err != nil {
		return fmt.Errorf("upstream %q: could not write its refresh token: %w", c.Server, err)
	}
	_, _ = fmt.Fprintf(out, "Authorized. The refresh token is in %s.\npao uses it from its next connection to %s; restart pao if it is already connected.\n", refresh.File, c.Server)
	return nil
}

// secretValue reads the node secret named name, from this process's
// environment or its file.
func secretValue(o config.Orchestrator, name string, env func(string) string) (string, error) {
	s, ok := o.Secret(name)
	if !ok {
		return "", fmt.Errorf("no secret named %q is configured", name)
	}
	if s.Env != "" {
		v := strings.TrimSpace(env(s.Env))
		if v == "" {
			return "", fmt.Errorf("secret %q: variable %s is empty here", name, s.Env)
		}
		return v, nil
	}
	b, err := os.ReadFile(s.File)
	if err != nil {
		return "", fmt.Errorf("secret %q: %w", name, err)
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("secret %q is empty", name)
	}
	return v, nil
}
