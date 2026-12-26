package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/migrate"
)

// ConfigMigrateRecipesCmd converts a node from recipes to profiles (ADR 0136).
type ConfigMigrateRecipesCmd struct {
	Path       string   `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
	RecipesDir string   `help:"Where the recipes are, when not where the node had them."`
	Name       []string `help:"Name a recipe's profile otherwise than the recipe's, as recipe=profile. Repeat for more."`
	Assign     []string `help:"Choose the profile of a trigger or task that matching by tags left with several or none, as trigger/<name>=<profile> or task/<id>=<profile>. Repeat for more."`
	Apply      bool     `help:"Write the migration. Without it the migration is only planned and reported."`
	Rollback   string   `help:"Put the node back as the backup in this directory kept it, instead of migrating." type:"existingdir"`
}

// Run implements config migrate-recipes.
func (c ConfigMigrateRecipesCmd) Run() error { return c.run(os.Stdout) }

func (c ConfigMigrateRecipesCmd) run(w io.Writer) error {
	if c.Rollback != "" {
		if err := migrate.Rollback(c.Rollback); err != nil {
			return err
		}
		_, err := fmt.Fprintf(w, "rolled back from %s\n", c.Rollback)
		return err
	}
	names, err := pairs(c.Name, "--name")
	if err != nil {
		return err
	}
	assign, err := pairs(c.Assign, "--assign")
	if err != nil {
		return err
	}
	rep, err := migrate.Run(migrate.Options{Config: c.Path, RecipesDir: c.RecipesDir, Names: names, Assign: assign, Apply: c.Apply})
	if rep != nil {
		if perr := printReport(w, rep, c.Apply); perr != nil {
			return errors.Join(err, perr)
		}
	}
	return err
}

func pairs(in []string, flag string) (map[string]string, error) {
	out := map[string]string{}
	for _, s := range in {
		k, v, ok := strings.Cut(s, "=")
		if !ok || k == "" || v == "" {
			return nil, fmt.Errorf("%s %q: want the form a=b", flag, s)
		}
		out[k] = v
	}
	return out, nil
}

func printReport(w io.Writer, r *migrate.Report, apply bool) error {
	var b strings.Builder
	for _, c := range r.Conversions {
		fmt.Fprintf(&b, "recipe %s -> profile %s (%s)\n", c.Recipe, c.Profile, c.Action)
	}
	for _, x := range r.Rewrites {
		switch {
		case x.Profile != "":
			fmt.Fprintf(&b, "%s %s -> profile %s\n", x.Kind, x.ID, x.Profile)
		default:
			fmt.Fprintf(&b, "%s %s needs a profile (%s)\n", x.Kind, x.ID, strings.Join(x.Candidates, ", "))
		}
	}
	fmt.Fprintf(&b, "harvests: %d attributed to a profile, %d with no known origin left unattributed\n", r.Harvests.Attributed, r.Harvests.Unattributed)
	for _, n := range r.Notes {
		fmt.Fprintln(&b, "note: "+n)
	}
	for _, p := range r.Problems {
		fmt.Fprintln(&b, "problem: "+p)
	}
	switch {
	case r.Applied:
		fmt.Fprintf(&b, "migrated; the originals and the conversion map are kept in %s (undo with --rollback %s)\n", r.Backup, r.Backup)
	case len(r.Problems) > 0:
		fmt.Fprintf(&b, "%d problem(s): nothing was written\n", len(r.Problems))
	case !apply:
		fmt.Fprintln(&b, "planned only: run again with --apply to write it")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
