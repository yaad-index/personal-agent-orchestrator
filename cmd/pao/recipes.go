package main

import (
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/recipe"
)

// RecipesCmd groups the commands on the recipes temporary agents spawn from.
type RecipesCmd struct {
	List RecipesListCmd `cmd:"" help:"List the recipes available to spawn from."`
}

// RecipesListCmd lists the recipes under the node's recipes directory.
type RecipesListCmd struct {
	Config string `arg:"" type:"existingfile" help:"Path to the orchestrator config file."`
}

// Run implements recipes list.
func (c RecipesListCmd) Run() error {
	cfg, err := config.Load(c.Config)
	if err != nil {
		return err
	}
	return listRecipes(os.Stdout, cfg.Orchestrator.RecipesDir)
}

func listRecipes(w io.Writer, dir string) error {
	set, err := recipe.LoadDir(dir)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, n := range set.Names() {
		r, _ := set.Get(n)
		if _, err := fmt.Fprintf(tw, "%s\t%s\n", n, r.Description); err != nil {
			return err
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	return set.Err()
}
