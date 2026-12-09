package temp

import (
	"fmt"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/recipe"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// SeedLatest seeds a launch from the latest harvest of its recipe's lineage
// that its launcher may read (ADR-0089).
const SeedLatest = "latest"

// seedBlock is the managed block of a seeded agent's instructions file, which
// tells it what its working directory continues (ADR-0089).
var seedBlock = skills.Delims{Begin: "<!-- pao:seed:begin -->", End: "<!-- pao:seed:end -->"}

// seedNote is the managed block that tells an agent seeded from m what its
// working directory continues.
func seedNote(m harvest.Manifest) string {
	return seedBlock.Begin + "\n" +
		"<!-- Written by pao when this agent was launched. Edits inside this block are replaced. -->\n\n" +
		fmt.Sprintf("Your working directory continues harvest %s of agent %s, from %s: what that run left is here, as it left it. Build on it.\n",
			m.ID, m.Agent, m.Time.UTC().Format(time.RFC3339)) +
		"\n" + seedBlock.End + "\n"
}

// seedFor is the harvest a launch from rec is seeded from, and whether there
// is one (ADR-0089). With no seed asked, there is none: a launch starts fresh.
// SeedLatest is the latest complete harvest of rec's lineage the launcher may
// read; an id names one, which must be of that lineage and complete, and
// which the launcher must be able to read, or it is not found. A seeded agent
// must have an instructions file, where it is told what it continues.
func (m *Manager) seedFor(req SpawnRequest, rec recipe.Recipe) (harvest.Manifest, bool, error) {
	if req.Seed == "" {
		return harvest.Manifest{}, false, nil
	}
	if rec.Profile.Instructions == "" {
		return harvest.Manifest{}, false, fmt.Errorf("%w: recipe %q's agents have no instructions file, so a seeded agent could not be told what its working directory continues", ErrBadRequest, rec.Name)
	}
	if req.Seed == SeedLatest {
		lineage, err := m.Harvests.Lineage(req.Requester, rec.Name)
		if err != nil {
			return harvest.Manifest{}, false, err
		}
		for _, h := range lineage {
			if h.Complete {
				return h, true, nil
			}
		}
		return harvest.Manifest{}, false, fmt.Errorf("%w: recipe %q has no complete harvest you may read to seed from", ErrBadRequest, rec.Name)
	}
	h, err := m.Harvests.Get(req.Requester, req.Seed)
	if err != nil {
		return harvest.Manifest{}, false, err
	}
	if h.Recipe != rec.Name && (h.Recipe != "" || !harvest.GeneratedFrom(h.Agent, rec.Name)) {
		return harvest.Manifest{}, false, fmt.Errorf("%w: harvest %s is not of recipe %q's lineage", ErrBadRequest, h.ID, rec.Name)
	}
	if !h.Complete {
		return harvest.Manifest{}, false, fmt.Errorf("%w: harvest %s is incomplete, so it does not hold the whole working directory it was taken from", ErrBadRequest, h.ID)
	}
	return h, true, nil
}
