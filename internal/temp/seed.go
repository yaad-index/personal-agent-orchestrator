package temp

import (
	"fmt"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/launch"
	"github.com/yaad-index/personal-agent-orchestrator/internal/skills"
)

// SeedLatest seeds a launch from the latest harvest of its profile's lineage
// that its launcher may read (ADR-0089).
const SeedLatest = "latest"

// seedBlock is the managed block of a seeded agent's instructions file, which
// tells it what its working directory continues (ADR-0089).
var seedBlock = skills.Delims{Begin: "<!-- pao:seed:begin -->", End: "<!-- pao:seed:end -->"}

// seedNote is the managed block that tells an agent launched from profile,
// seeded from m, what its working directory continues.
func seedNote(m harvest.Manifest, profile string) string {
	return seedBlock.Begin + "\n" +
		"<!-- Written by pao when this agent was launched. Edits inside this block are replaced. -->\n\n" +
		fmt.Sprintf("Your working directory continues harvest %s of agent %s, from %s%s: %s Build on it.\n",
			m.ID, m.Agent, m.Time.UTC().Format(time.RFC3339), seedOrigin(m, profile), seedContents(m)) +
		"\n" + seedBlock.End + "\n"
}

// seedOrigin says where a harvest of another profile, or of none, came from,
// so the agent is never misled about its working directory (ADR-0096 point
// 3). A harvest of the launch's own profile needs no word.
func seedOrigin(m harvest.Manifest, profile string) string {
	switch m.Profile {
	case profile:
		return ""
	case "":
		return ", a run that records no profile"
	default:
		return fmt.Sprintf(", a run of profile %s, not of %s", m.Profile, profile)
	}
}

// seedContents says what of the harvest is here: what its run left, as it
// left it, unless the operator changed it since (ADR-0095 point 4).
func seedContents(m harvest.Manifest) string {
	if !m.Curated() {
		return "what that run left is here, as it left it."
	}
	var added, deleted []string
	var last time.Time
	for _, c := range m.Changes {
		if c.Op != harvest.ChangeLabel {
			last = c.Time
		}
		switch c.Op {
		case harvest.ChangeAdd:
			added = append(added, c.Path)
		case harvest.ChangeDelete:
			deleted = append(deleted, c.Path)
		}
	}
	out := "what that run left is here, with the operator's changes since, the last at " + last.UTC().Format(time.RFC3339) + ":"
	if len(added) > 0 {
		out += " added " + list(added) + ";"
	}
	if len(deleted) > 0 {
		out += " deleted " + list(deleted) + ";"
	}
	return strings.TrimSuffix(out, ";") + "."
}

// list names paths, the first few of them when there are many.
func list(paths []string) string {
	const show = 10
	if len(paths) <= show {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:show], ", "), len(paths)-show)
}

// seedFor is the harvest a launch from rec is seeded from, and whether there
// is one (ADR-0089). With no seed asked, there is none: a launch starts fresh.
// SeedLatest is the latest complete harvest of rec's lineage the launcher may
// read; an id names one, which must be complete and which the launcher must be
// able to read, or it is not found. The operator's may be any harvest; an
// agent's must be of rec's lineage (ADR-0096). A seeded agent
// must have an instructions file, where it is told what it continues.
func (m *Manager) seedFor(req SpawnRequest, rec launch.Definition) (harvest.Manifest, bool, error) {
	if req.Seed == "" {
		return harvest.Manifest{}, false, nil
	}
	if req.OneOff {
		return harvest.Manifest{}, false, fmt.Errorf("%w: task one-offs must start fresh", ErrBadRequest)
	}
	if rec.Instructions == "" {
		return harvest.Manifest{}, false, fmt.Errorf("%w: profile %q's agents have no instructions file, so a seeded agent could not be told what its working directory continues", ErrBadRequest, rec.Name)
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
		return harvest.Manifest{}, false, fmt.Errorf("%w: profile %q has no complete harvest you may read to seed from", ErrBadRequest, rec.Name)
	}
	h, err := m.Harvests.Get(req.Requester, req.Seed)
	if err != nil {
		return harvest.Manifest{}, false, err
	}
	// The operator may seed from any harvest it may read; an agent only from
	// its profile's lineage (ADR-0096 point 4).
	if req.Requester.Kind != access.KindOperator && !h.InLineage(rec.Name) {
		return harvest.Manifest{}, false, fmt.Errorf("%w: harvest %s is not of profile %q's lineage", ErrBadRequest, h.ID, rec.Name)
	}
	if !h.Complete {
		return harvest.Manifest{}, false, fmt.Errorf("%w: harvest %s is incomplete, so it does not hold the whole working directory it was taken from", ErrBadRequest, h.ID)
	}
	return h, true, nil
}
