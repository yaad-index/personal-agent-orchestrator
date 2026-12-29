package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// ReloadCmd asks the running node to read its configuration again and put it
// in effect, whole or not at all (ADR-0120). SIGHUP to the node does the same.
type ReloadCmd struct {
	NodeFlags
}

// Run implements reload.
func (c ReloadCmd) Run() error { return c.run(os.Stdout) }

func (c ReloadCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	res, err := cl.Reload(ctx)
	if err != nil {
		return err
	}
	if len(res.Applied) == 0 {
		_, err = fmt.Fprintln(w, "reloaded: nothing changed")
	} else {
		_, err = fmt.Fprintf(w, "reloaded: %s\n", strings.Join(res.Applied, ", "))
	}
	for _, n := range res.Notes {
		if err == nil {
			_, err = fmt.Fprintf(w, "note: %s\n", n)
		}
	}
	for _, m := range res.Mounts {
		if err == nil {
			_, err = fmt.Fprintln(w, m)
		}
	}
	return err
}
