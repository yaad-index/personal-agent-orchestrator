package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/migrate"
)

// ConfigMigrateProfilesCmd converts a node from sources to profiles (ADR 0136).
type ConfigMigrateProfilesCmd struct {
	Path      string   `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
	LegacyDir string   `help:"Override the directory containing legacy launch definitions."`
	Name      []string `help:"Map an old launch name to a profile with source=profile. Repeat for more."`
	Assign    []string `help:"Choose the profile of a trigger or task that matching by tags left with several or none, as trigger/<name>=<profile> or task/<id>=<profile>. Repeat for more."`
	Apply     bool     `help:"Write the migration. Without it the migration is only planned and reported."`
	Rollback  string   `help:"Put the node back as the backup in this directory kept it, instead of migrating." type:"existingdir"`
}

// Run implements config migrate-profiles.
func (c ConfigMigrateProfilesCmd) Run() error { return c.run(os.Stdout) }

func (c ConfigMigrateProfilesCmd) run(w io.Writer) error {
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
	rep, err := migrate.Run(migrate.Options{Config: c.Path, LegacyDir: c.LegacyDir, Names: names, Assign: assign, Apply: c.Apply})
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
		fmt.Fprintf(&b, "source %s -> profile %s (%s)\n", c.Source, c.Profile, c.Action)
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

// ConfigMigrateWorkflowsCmd reduces former-workflow profiles to provider-model
// pairs, moving what they carried to tags and skills (#914).
type ConfigMigrateWorkflowsCmd struct {
	Path     string   `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
	Name     []string `help:"Name the basic profile of a former-workflow profile, as profile=basic. Repeat for more."`
	Apply    bool     `help:"Write the migration. Without it the migration is only planned and reported."`
	Rollback string   `help:"Put the node back as the backup in this directory kept it, instead of migrating." type:"existingdir"`
}

// Run implements config migrate-workflows.
func (c ConfigMigrateWorkflowsCmd) Run() error { return c.run(os.Stdout) }

func (c ConfigMigrateWorkflowsCmd) run(w io.Writer) error {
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
	rep, err := migrate.Workflows(migrate.WorkflowOptions{Config: c.Path, Names: names, Apply: c.Apply})
	if rep != nil {
		if perr := printWorkflowReport(w, rep, c.Apply); perr != nil {
			return errors.Join(err, perr)
		}
	}
	return err
}

func printWorkflowReport(w io.Writer, r *migrate.WorkflowReport, apply bool) error {
	var b strings.Builder
	for _, x := range r.Reductions {
		fmt.Fprintf(&b, "profile %s -> profile %s (%s), tag %s", x.Profile, x.Basic, x.Action, x.Tag)
		if len(x.LaunchTools) > 0 {
			fmt.Fprintf(&b, ", launch_tools %s", strings.Join(x.LaunchTools, ","))
		}
		if x.Sandbox != "" {
			fmt.Fprintf(&b, ", sandbox %s", x.Sandbox)
		}
		if x.Skill != "" {
			fmt.Fprintf(&b, ", skill %s", x.Skill)
		}
		b.WriteString("\n")
	}
	for _, x := range r.Rewrites {
		fmt.Fprintf(&b, "%s %s -> profile %s, tag %s added\n", x.Kind, x.ID, x.Profile, strings.Join(x.Extra, ","))
	}
	for _, n := range r.Notes {
		fmt.Fprintln(&b, "note: "+n)
	}
	for _, p := range r.Problems {
		fmt.Fprintln(&b, "problem: "+p)
	}
	switch {
	case len(r.Reductions) == 0:
		fmt.Fprintln(&b, "no profile carries a workflow: nothing to do")
	case r.Applied:
		fmt.Fprintf(&b, "migrated; the originals and the map are kept in %s (undo with --rollback %s)\n", r.Backup, r.Backup)
	case len(r.Problems) > 0:
		fmt.Fprintf(&b, "%d problem(s): nothing was written\n", len(r.Problems))
	case !apply:
		fmt.Fprintln(&b, "planned only: run again with --apply to write it")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
