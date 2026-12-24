package egress

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/runsecret"
)

// fileSecrets are the secrets an agent may be given that name no hosts to be
// put in at, so each is given as a file (ADR-0109 point 1), by name with the
// tags one of which an agent must carry to have it; none for a secret that
// sets none.
type fileSecrets map[string][]string

// FileSecretsOf selects the agent secrets delivered as files.
func FileSecretsOf(o config.Orchestrator) fileSecrets {
	out := fileSecrets{}
	for _, s := range o.Secrets {
		if s.Inject == nil && o.ForAgents(s.Name) {
			out[s.Name] = slices.Clone(s.Tags)
		}
	}
	return out
}

func (f fileSecrets) names() []string {
	out := make([]string, 0, len(f))
	for name := range f {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// Granted are the file-held secrets an agent carrying tags has: those one of
// whose tags it carries. A secret with no tags reaches no agent.
func (f fileSecrets) Granted(tags []string) []string {
	var out []string
	for _, name := range f.names() {
		if carriesOne(tags, f[name]) {
			out = append(out, name)
		}
	}
	return out
}

// carriesOne reports whether tags hold one of want; never for an empty want.
func carriesOne(tags, want []string) bool {
	return slices.ContainsFunc(want, func(t string) bool { return slices.Contains(tags, t) })
}

// secretsEvery is how often each running agent's file-held secrets are put in
// step with the tags it carries, so a grant or a revocation holds within it.
const secretsEvery = 5 * time.Second

// KeepSecretsInStep puts each running agent's file-held secrets in step with
// the tags it carries now, every secretsEvery, until ctx ends. A failure is
// logged when it first shows and again when it changes.
func KeepSecretsInStep(ctx context.Context, store *runsecret.Store, f fileSecrets, carried func(agent string) []string) {
	if len(f) == 0 {
		return
	}
	last := map[string]string{}
	t := time.NewTicker(secretsEvery)
	defer t.Stop()
	for {
		syncSecrets(store, f, carried, last)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func syncSecrets(store *runsecret.Store, f fileSecrets, carried func(agent string) []string, last map[string]string) {
	for _, agent := range store.Agents() {
		why := ""
		if err := store.Sync(agent, f.Granted(carried(agent))); err != nil {
			why = err.Error()
		}
		if why != last[agent] && why != "" {
			slog.Warn("an agent's file-held secrets could not all be put in place", "agent", agent, "error", why)
		}
		last[agent] = why
	}
}
