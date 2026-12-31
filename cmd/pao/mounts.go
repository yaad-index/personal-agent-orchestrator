package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
)

// MountsCmd shows and cleans up the folders tags mount into agents
// (ADR-0144).
type MountsCmd struct {
	List  MountsListCmd  `cmd:"" help:"Every mount, with its agent, tags, folder, place and mode; the changes that wait for an agent's next restart; and the leftovers no live agent owns."`
	Clean MountsCleanCmd `cmd:"" help:"Remove the leftovers no live agent owns: empty mount points, stale records and holds. Shows what it will remove and asks first, unless --yes. Never touches what is in a folder."`
}

// MountsListCmd lists the mounts.
type MountsListCmd struct {
	NodeFlags
	Agent string `help:"Only this agent's mounts."`
}

// Run implements mounts list.
func (c MountsListCmd) Run() error { return c.run(os.Stdout) }

func (c MountsListCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	m, err := cl.Mounts(ctx, c.Agent)
	if err != nil {
		return err
	}
	return printMounts(w, m)
}

func printMounts(w io.Writer, m apitypes.MountsJSON) error {
	var b strings.Builder
	if len(m.Mounts) == 0 {
		b.WriteString("no folder is mounted in a running agent\n")
	} else {
		b.WriteString("AGENT\tTAGS\tFOLDER\tAT\tMODE\n")
		for _, x := range m.Mounts {
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n", x.Agent, strings.Join(x.Tags, ","), x.Folder, x.At, x.Mode)
		}
	}
	if len(m.Pending) > 0 {
		b.WriteString("\npending, applied at each agent's next restart:\n")
		for _, p := range m.Pending {
			fmt.Fprintf(&b, "  %s\n", p.Message)
		}
	}
	if len(m.Leftovers) > 0 {
		b.WriteString("\nleftovers no live agent owns (pao mounts clean removes them):\n")
		writeLeftovers(&b, m.Leftovers)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeLeftovers(b *strings.Builder, ls []apitypes.LeftoverJSON) {
	for _, l := range ls {
		where := l.Path
		if where == "" {
			where = l.Folder
		}
		fmt.Fprintf(b, "  %s of %s: %s\n", l.Kind, l.Agent, where)
	}
}

// MountsCleanCmd removes the leftovers.
type MountsCleanCmd struct {
	NodeFlags
	Yes bool `help:"Remove without asking first."`
}

// Run implements mounts clean.
func (c MountsCleanCmd) Run() error { return c.run(os.Stdin, os.Stdout) }

func (c MountsCleanCmd) run(in io.Reader, w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	m, err := cl.Mounts(ctx, "")
	if err != nil {
		return err
	}
	if len(m.Leftovers) == 0 {
		_, err = fmt.Fprintln(w, "nothing to clean: every mount belongs to a live agent")
		return err
	}
	var b strings.Builder
	b.WriteString("this removes:\n")
	writeLeftovers(&b, m.Leftovers)
	if _, err := io.WriteString(w, b.String()); err != nil {
		return err
	}
	if !c.Yes {
		if _, err := fmt.Fprint(w, "remove them? [y/N] "); err != nil {
			return err
		}
		answer, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			_, err = fmt.Fprintln(w, "nothing removed")
			return err
		}
	}
	out, err := cl.CleanMounts(ctx, m.Leftovers)
	if err != nil {
		return err
	}
	b.Reset()
	fmt.Fprintf(&b, "removed %d\n", len(out.Removed))
	for _, e := range out.Errors {
		fmt.Fprintf(&b, "not removed: %s\n", e)
	}
	_, err = io.WriteString(w, b.String())
	return err
}
