package main

import (
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"
)

// BudgetCmd groups the budget commands.
type BudgetCmd struct {
	Show BudgetShowCmd `cmd:"" default:"withargs" help:"Each account's budget as the running node last read it (the default)."`
}

// BudgetShowCmd shows each account's budget as the running node last read it.
type BudgetShowCmd struct{ NodeFlags }

// Run implements budget show.
func (c BudgetShowCmd) Run() error { return c.run(os.Stdout) }

func (c BudgetShowCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	accounts, err := cl.Budget(ctx)
	if err != nil {
		return err
	}
	if len(accounts) == 0 {
		_, err := fmt.Fprintln(w, "no accounts configured")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, a := range accounts {
		var line string
		switch {
		case a.State == "readable" && a.Week != nil && a.FiveHour == nil:
			line = fmt.Sprintf("week %.0f%% left\t\tread %s", a.Week.Left, a.ReadAt.Format(time.RFC3339))
		case a.State == "readable" && a.Week != nil && a.FiveHour != nil:
			line = fmt.Sprintf("week %.0f%% left\tfive-hour %.0f%% left\tread %s", a.Week.Left, a.FiveHour.Left, a.ReadAt.Format(time.RFC3339))
			if a.Retrying != "" {
				line += fmt.Sprintf(" (last read failed: %s; again at %s)", a.Retrying, a.RetryAt.Format(time.RFC3339))
			}
		case a.State == "unknown":
			line = fmt.Sprintf("UNKNOWN since %s\t%s\t", a.Since.Format(time.RFC3339), a.Unknown)
			if a.Week != nil && a.FiveHour == nil {
				line += fmt.Sprintf("last: week %.0f%% left, read %s", a.Week.Left, a.ReadAt.Format(time.RFC3339))
			} else if a.Week != nil && a.FiveHour != nil {
				line = fmt.Sprintf("UNKNOWN since %s\t%s\tlast: week %.0f%% left, five-hour %.0f%% left, read %s", a.Since.Format(time.RFC3339), a.Unknown, a.Week.Left, a.FiveHour.Left, a.ReadAt.Format(time.RFC3339))
			}
		case a.State == "fault":
			line = fmt.Sprintf("FAULT since %s\t%s\t", a.Since.Format(time.RFC3339), a.Fault)
			if !a.RetryAt.IsZero() {
				line = fmt.Sprintf("FAULT since %s\t%s\tagain at %s", a.Since.Format(time.RFC3339), a.Fault, a.RetryAt.Format(time.RFC3339))
			}
		default:
			line = "no budget\t\t"
		}
		if a.Week != nil && !a.Week.Resets.IsZero() {
			line += "  week resets " + a.Week.Resets.Format(time.RFC3339)
		}
		if a.FiveHour != nil && !a.FiveHour.Resets.IsZero() {
			line += "  five-hour resets " + a.FiveHour.Resets.Format(time.RFC3339)
		}
		headroom := "no headroom"
		if a.Headroom {
			headroom = "headroom"
		}
		if a.Rule != "" {
			headroom += " (" + a.Rule + ")"
		}
		// A window can reset while its last figure is still displayed.
		if !a.Bootstrap.IsZero() && (a.State == "unknown" || a.Bootstrap.After(a.ReadAt)) {
			headroom += fmt.Sprintf(" (last dispatch with the figure unknown at %s)", a.Bootstrap.Format(time.RFC3339))
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Account, a.State, line, headroom); err != nil {
			return err
		}
	}
	return tw.Flush()
}
