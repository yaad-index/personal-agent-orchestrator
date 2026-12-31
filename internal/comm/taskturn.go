package comm

import (
	"context"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
	"github.com/yaad-index/personal-agent-orchestrator/internal/route"
)

// taskTurn is a turn pao started with a message about a task (ADR-0088). It
// has no conversation of origin: what the agent says in it is for the people
// the task is for, each on the one channel of theirs that shows it.
type taskTurn struct {
	people []string
	// seq tells this turn from a later one, for DeliverForTask's undo.
	seq uint64
}

// DeliverForTask delivers pao's message about a task to the agent working it
// or owning it, and starts the agent's turn for the task's owner (ADR-0088):
// the turn has no conversation of origin, whatever conversation spoke to the
// agent last, and what the agent says in it goes to the owner alone. A task an
// agent owns is for the user that agent belongs to; the operator's, or one of
// an agent of no user, is for the operators. Where the delivery fails, the
// agent's turn is put back as it was, as for a message from a channel.
func (l *Layer) DeliverForTask(ctx context.Context, p core.Profile, m core.Message, owner access.Subject) []route.Result {
	people := l.peopleFor(owner)
	l.mu.Lock()
	prev, had := l.origins[p.Name]
	prevTask, hadTask := l.tasked[p.Name]
	l.turnSeq++
	set := taskTurn{people: people, seq: l.turnSeq}
	delete(l.origins, p.Name)
	l.tasked[p.Name] = set
	l.mu.Unlock()

	results := l.router.Deliver(ctx, []core.Profile{p}, m)
	for _, r := range results {
		if r.Err == nil {
			continue
		}
		l.mu.Lock()
		now, ok := l.tasked[p.Name]
		_, moved := l.origins[p.Name]
		if ok && now.seq == set.seq && !moved {
			restoreTurn(l, p.Name, prev, had, prevTask, hadTask)
		}
		l.mu.Unlock()
		break
	}
	return results
}

// restoreTurn puts an agent's turn back to what it was, under l.mu.
func restoreTurn(l *Layer, agent string, prev turn, had bool, prevTask taskTurn, hadTask bool) {
	if had {
		l.origins[agent] = prev
	} else {
		delete(l.origins, agent)
	}
	if hadTask {
		l.tasked[agent] = prevTask
	} else {
		delete(l.tasked, agent)
	}
}

// peopleFor is who a task of owner's is for: the user an owning agent belongs
// to, and otherwise every operator who owns a channel.
func (l *Layer) peopleFor(owner access.Subject) []string {
	if l.identity == nil {
		return nil
	}
	if owner.Kind == access.KindPerson {
		return []string{owner.Name}
	}
	if owner.Kind == access.KindAgent {
		if user := l.userOf(owner.Name); user != "" {
			return []string{user}
		}
	}
	return l.operatorOwners()
}
