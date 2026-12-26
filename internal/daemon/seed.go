package daemon

import (
	"fmt"
	"log/slog"
	"os"
	"slices"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/grants"
)

// Only configured agents supply initial grants. Launch profiles carry no tags.
func operatorSeed(profiles []core.Profile) (seed []access.Grant) {
	var tags []string
	add := func(ts []string) {
		for _, t := range ts {
			if !slices.Contains(tags, t) {
				tags = append(tags, t)
			}
		}
	}
	for _, p := range profiles {
		if len(p.Tags) == 0 {
			seed = append(seed, access.Grant{Subject: access.Operator, Kind: access.ResourceAgent, Name: p.Name})
		}
		add(p.Tags)
	}
	slices.Sort(tags)
	for _, t := range tags {
		seed = append(seed, access.Grant{Subject: access.Operator, Kind: access.ResourceAgent, Tag: t})
	}
	return seed
}

// seedOperator writes the operator's seed into a node that has run before, the
// first time it starts with an access matrix, so the upgrade does not cut the
// operator off from its own agents. A node that has never run starts with no
// grants at all (ADR-0012 point 2), and a node that has grants already is left
// as it is. ranBefore says whether the node had kept state before this start.
func (nb nodeBackends) seedOperator(store *grants.Store, ranBefore bool, profiles []core.Profile) error {
	if store.Found() || !ranBefore {
		return nil
	}
	seed := operatorSeed(profiles)
	if err := store.Seed(seed); err != nil {
		return fmt.Errorf("seeding the operator's grants: %w", err)
	}
	for _, g := range seed {
		slog.Info("seeded an operator grant from the configuration", "grant", grants.EntryOf(g))
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
