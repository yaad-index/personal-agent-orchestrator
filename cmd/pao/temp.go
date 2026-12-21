package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/channel/local"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
)

// NodeFlags say how to reach a running node's local channel.
type NodeFlags struct {
	URL      string `help:"Base URL of the node's local channel." default:"http://127.0.0.1:7744" env:"PAO_URL"`
	TokenEnv string `name:"token-env" help:"Environment variable holding the channel token." default:"PAO_TOKEN"`
}

func (f NodeFlags) client() (*local.Client, error) {
	token := os.Getenv(f.TokenEnv)
	if token == "" {
		return nil, fmt.Errorf("environment variable %s is empty", f.TokenEnv)
	}
	return &local.Client{URL: f.URL, Token: token}, nil
}

func opCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Minute)
}

// SpawnCmd starts a temporary agent from a recipe.
type SpawnCmd struct {
	NodeFlags
	Recipe   string   `arg:"" help:"Recipe to spawn from (see 'pao recipes list')."`
	Name     string   `help:"Name for the agent. Default: generated from the recipe."`
	Channel  string   `help:"Channel it talks on, and answers on if the channel takes chat. Default: the node's only channel."`
	On       string   `help:"Node of the mesh to start it on. Default: the node asked."`
	Tag      []string `help:"A tag for the agent besides its recipe's; repeatable. Each must be a tag the operator's grants reach."`
	User     string   `help:"The person on the node the agent belongs to. Default: the node's owner."`
	TakeOver bool     `help:"Take the channel from the agent that answers there, until this one ends, when it is put back. Without it, a channel that has an agent refuses the spawn." name:"take-over"`
	Seed     string   `help:"Make its working directory from a harvest of the recipe's (see 'pao harvests'), or 'latest' for the newest one, in place of the recipe's source. Default: a fresh one."`
	Checkout string   `help:"Check out this ref of the recipe's repository in place of its own: a pull request's head (pull/<n>/head), a branch, a tag or a commit."`
	Mode     string   `enum:",ask,auto,skip,plan" default:"" help:"Its permission mode: ask, auto, skip or plan (ADR-0094, ADR-0104). Default: none, which is ask unless a tag it carries sets one."`
}

// Run implements spawn.
func (c SpawnCmd) Run() error { return c.run(os.Stdout) }

func (c SpawnCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	name, err := cl.SpawnAs(ctx, local.SpawnRequestJSON{Recipe: c.Recipe, Name: c.Name, Channel: c.Channel, Node: c.On, Tags: c.Tag, User: c.User, TakeOver: c.TakeOver, Seed: c.Seed, Mode: c.Mode, Checkout: c.Checkout})
	if name != "" {
		// Even when it did not become ready the agent exists: say its name, so
		// it can be inspected or killed.
		if _, werr := fmt.Fprintln(w, name); werr != nil && err == nil {
			err = werr
		}
	}
	return err
}

// KillCmd tears a temporary agent down, harvesting its outputs first unless
// told not to (ADR-0092).
type KillCmd struct {
	NodeFlags
	Name      string `arg:"" help:"Temporary agent to kill."`
	NoCollect bool   `name:"no-collect" help:"End it without harvesting: its working directory is removed and nothing of it is kept."`
}

// Run implements kill.
func (c KillCmd) Run() error { return c.run(os.Stdout) }

func (c KillCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	res, err := cl.Kill(ctx, c.Name, c.NoCollect)
	if err != nil {
		return err
	}
	if res.NotCollected {
		_, err = fmt.Fprintln(w, "ended without collecting: nothing it made was kept")
		if err == nil && res.WorkdirKept {
			_, err = fmt.Fprintln(w, "the workdir could not be removed, so it was kept")
		}
		return err
	}
	_, err = fmt.Fprintln(w, res.Harvest.Summary())
	if err == nil && res.WorkdirKept {
		_, err = fmt.Fprintln(w, "the workdir was kept: the harvest was incomplete")
	}
	return err
}

// CollectCmd harvests a stopped agent the operator launched without ending
// it (ADR-0121 point 3): its home is copied, and it stays as it is.
type CollectCmd struct {
	NodeFlags
	Name string `arg:"" help:"Stopped agent to collect."`
}

// Run implements collect.
func (c CollectCmd) Run() error { return c.run(os.Stdout) }

func (c CollectCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	m, err := cl.Collect(ctx, c.Name)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, m.Summary())
	return err
}

// AgentsCmd lists the temporary agents and their status flags, and with --all
// the node's configured agents too.
type AgentsCmd struct {
	NodeFlags
	All bool `help:"Also list the node's configured agents."`
}

// Run implements agents.
func (c AgentsCmd) Run() error { return c.run(os.Stdout) }

func (c AgentsCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	agents, err := cl.Agents(ctx)
	if err != nil {
		return err
	}
	var configured []local.NodeAgentJSON
	if c.All {
		info, err := cl.Node(ctx)
		if err != nil {
			return err
		}
		for _, a := range info.Agents {
			if !a.Temporary {
				configured = append(configured, a)
			}
		}
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	// A configured agent has no flag, recipe or channel of a temporary one.
	for _, a := range configured {
		suffix := staleMark(a.Stale)
		if a.LoginIssue != "" {
			suffix += "\t" + a.LoginIssue
		}
		if _, err := fmt.Fprintf(tw, "%s\t-\t%s\t-\t-\t-%s\n", a.Name, a.State, suffix); err != nil {
			return err
		}
	}
	for _, a := range agents {
		node := a.Node
		if node == "" {
			node = "-"
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s%s\n", a.Name, a.Flag, a.State, a.Recipe, a.Channel, node, staleMark(a.Stale)); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// staleMark is the last column of a listed agent taken back after a restart,
// and not on a new link to pao since; empty for any other.
func staleMark(stale bool) string {
	if stale {
		return "\tstale link: restart advised"
	}
	return ""
}

// HarvestsCmd groups the commands on harvested outputs.
type HarvestsCmd struct {
	List HarvestsListCmd `cmd:"" help:"List harvests."`
	Show HarvestsShowCmd `cmd:"" help:"Show one harvest and its files."`
	Cat  HarvestsCatCmd  `cmd:"" help:"Print one harvested file."`
	Rm   HarvestsRmCmd   `cmd:"" help:"Delete a harvest."`
}

// HarvestsListCmd lists harvests, newest first.
type HarvestsListCmd struct {
	NodeFlags
	On     string `help:"Node of the mesh to list the harvests of. Default: the node asked."`
	Recipe string `help:"Only the harvests of agents spawned from this recipe: what 'pao spawn --seed' may continue."`
}

// Run implements harvests list.
func (c HarvestsListCmd) Run() error { return c.run(os.Stdout) }

func (c HarvestsListCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	var hs []harvest.Manifest
	switch {
	case c.Recipe != "" && c.On != "":
		return errors.New("--recipe lists the node asked: a seed is a harvest of the node the agent is spawned on")
	case c.Recipe != "":
		hs, err = cl.Lineage(ctx, c.Recipe)
	default:
		hs, err = cl.Harvests(ctx, c.On)
	}
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, h := range hs {
		state := "complete"
		if !h.Complete {
			state = "INCOMPLETE"
		}
		if _, err := fmt.Fprintf(tw, "%s\t%d file(s)\t%s\t%s\n", h.ID, len(h.Files), state, h.Requester); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// HarvestsShowCmd shows one harvest.
type HarvestsShowCmd struct {
	NodeFlags
	ID string `arg:"" help:"Harvest id."`
}

// Run implements harvests show.
func (c HarvestsShowCmd) Run() error { return c.run(os.Stdout) }

func (c HarvestsShowCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	m, err := cl.Harvest(ctx, c.ID)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\nrequested by %s at %s\n", m.Summary(), m.Requester, m.Time.Format(time.RFC3339))
	return err
}

// HarvestsCatCmd prints one harvested file to standard output.
type HarvestsCatCmd struct {
	NodeFlags
	ID   string `arg:"" help:"Harvest id."`
	Path string `arg:"" help:"File path inside the harvest, as 'harvests show' lists it."`
}

// Run implements harvests cat.
func (c HarvestsCatCmd) Run() error { return c.run(os.Stdout) }

func (c HarvestsCatCmd) run(w io.Writer) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	b, err := cl.HarvestFile(ctx, c.ID, c.Path)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// HarvestsRmCmd deletes a harvest.
type HarvestsRmCmd struct {
	NodeFlags
	ID string `arg:"" help:"Harvest id."`
}

// Run implements harvests rm.
func (c HarvestsRmCmd) Run() error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	ctx, cancel := opCtx()
	defer cancel()
	return cl.DeleteHarvest(ctx, c.ID)
}
