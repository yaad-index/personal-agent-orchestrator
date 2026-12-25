package builtin

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
)

var claudeNotes = map[string]string{
	"Sign in":                    "Agents can share the service user's CLI login or use [account login tokens](claude-code.md#2-choose-how-it-signs-in).",
	"Use an existing project":    "Let pao assign the home and [mount a project by tag](permissions.md#a-tags-folders).",
	"Run unattended":             "Pao supplies the gate hook. Its rules and the agent's mode govern each call.",
	"Edit and test":              "Authorize the file tools and shell commands the job needs.",
	"Schedule an existing agent": "Use an account with enough budget headroom.",
	"Start a temporary agent":    "[Recipes](agents.md#recipes) support manual launches and scheduled one-offs, including checkout attachments and harvests.",
	"Grant tools and skills":     "Tags grant tools and list skills in the agent's instructions.",
	"Carry memory between tasks": "A [memory folder](permissions.md#a-memory-folder) can persist native auto-memory across disposable agents.",
	"Restrict built-in tools":    "Move any custom `--tools` startup option into [template settings](agents.md#turning-an-agents-own-tools-off).",
	"Follow a conversation":      "Pao reads project JSONL transcripts.",
}
var codexNotes = map[string]string{
	"Sign in":                    "Sign in separately per home or [choose the service login](codex.md#share-your-native-login) for individual agents on the same account.",
	"Use an existing project":    "Use the [same mount setup](codex.md#7-mount-an-existing-project). Keep private Codex state outside the project.",
	"Run unattended":             "For configured agents, review the generated gate hook in the pane before unattended use and again if it changes. Auto and skip cannot accept that review.",
	"Edit and test":              "Enable [patches](#allow-patches-in-a-configured-workspace) and [commands](#run-commands-in-a-configured-workspace). Authorize `apply_patch` and `Bash` separately. Confined commands use the agent's egress proxy.",
	"Schedule an existing agent": "[Pin a named workspace](#schedule-work-for-research) before first launch. Match the budget reader to the account's limit windows.",
	"Start a temporary agent":    "[Read-only reviewers](codex.md#read-only-recipes) use a shared ChatGPT login and a managed gate in a confined workspace.",
	"Grant tools and skills":     "Tags also apply. Allow [skill file reads](#read-tag-skills-in-a-configured-workspace) for the skills listed in `AGENTS.md`.",
	"Carry memory between tasks": "A writable memory tag enables [native memory](codex.md#native-memory) automatically for configured agents. Use `--enable memories` for private memory. Tested summary reuse across agents and extraction after restart.",
	"Restrict built-in tools":    "See [tool exclusions](#exclude-codex-tools). The default profile is read-only. Web search stays disabled.",
	"Follow a conversation":      "Pao needs one identifiable primary conversation once transcripts appear. An ambiguous selection blocks delivery and adoption. Relaunch excludes previous sessions from delivery and keeps them for extraction only when memory is enabled in the same folder.",
}
var workflows = []string{"Sign in", "Use an existing project", "Run unattended", "Edit and test", "Schedule an existing agent", "Start a temporary agent", "Grant tools and skills", "Carry memory between tasks", "Isolate settings", "Restrict built-in tools", "Compact context", "Follow a conversation", "Budget windows"}

func (h harness) describe(workflow, name string, table backend.Table) string {
	switch workflow {
	case "Restrict built-in tools":
		text := fmt.Sprintf("Use `tools.keep: [%s]` or `tools.disable: [%s]`. ", h.keep, h.disable)
		if h.rejectsAll {
			text += "PAO rejects `tools.disable: all`. "
		} else if td, ok := table[name].(backend.ToolDisabler); ok && len(td.PaoNeeds()) > 0 {
			text += "Even `tools.disable: all` retains `" + strings.Join(td.PaoNeeds(), "`, `") + "`. "
		}
		return text + h.notes[workflow]
	case "Follow a conversation":
		return fmt.Sprintf("Format `%s`. %s", h.format, h.notes[workflow])
	case "Use an existing project":
		text := h.notes[workflow]
		if h.workdirRefusal != "" {
			text += " Each agent needs a separate workdir."
		}
		return text
	case "Isolate settings":
		text := "All inheritance categories can be excluded."
		if len(h.mustInherit) > 0 {
			text = "Must inherit `" + strings.Join(h.mustInherit, "`, `") + "`. Review these sources before launch."
		}
		if len(h.cannotInherit) > 0 {
			text += " Cannot inherit `" + strings.Join(h.cannotInherit, "`, `") + "`."
		}
		return text
	case "Budget windows":
		var windows []string
		for _, id := range slices.Sorted(maps.Keys(h.meters)) {
			kind := "five-hour and weekly"
			if h.meters[id].weeklyOnly {
				kind = "weekly only"
			}
			windows = append(windows, fmt.Sprintf("`%s` (%s)", id, kind))
		}
		if len(windows) == 0 {
			return "No subscription reader."
		}
		return strings.Join(windows, ". ") + "."
	case "Compact context":
		if r, ok := table[name].(backend.ContextReporter); ok {
			return fmt.Sprintf("Use the [compaction policy](agents.md#compacting-an-agent) with `reader: %s` and `/compact`.", r.ContextReader().Format())
		}
		return "No context reader."
	}
	return h.notes[workflow]
}

var writeComparison = flag.Bool("write-comparison", false, "update the runtime comparison in the operator guide")

func TestRuntimeComparison(t *testing.T) {
	const path = "../../../docs/multi-runtime.md"
	const begin = "<!-- BEGIN generated harness comparison -->"
	const end = "<!-- END generated harness comparison -->"
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	before, rest, ok := strings.Cut(string(data), begin)
	require.True(t, ok)
	_, after, ok := strings.Cut(rest, end)
	require.True(t, ok)
	table := Table()
	names := slices.Sorted(maps.Keys(table))
	var out strings.Builder
	row := func(label string, cell func(string) string) {
		out.WriteString("| " + label + " |")
		for _, name := range names {
			text := cell(name)
			require.NotEmpty(t, text, "%s needs a %s declaration", name, label)
			require.NotContains(t, text, "|")
			out.WriteString(" " + text + " |")
		}
		out.WriteString("\n")
	}
	row("Workflow", func(name string) string { return contracts[name].title })
	out.WriteString(strings.Repeat("|---", len(names)+1) + "|\n")
	for _, workflow := range workflows {
		row(workflow, func(name string) string { return contracts[name].describe(workflow, name, table) })
	}
	want := before + begin + "\n\n" + out.String() + "\n" + end + after
	if *writeComparison {
		require.NoError(t, os.WriteFile(path, []byte(want), 0644))
		return
	}
	if string(data) != want {
		t.Fatal("stale comparison table: run go generate ./internal/backend/builtin")
	}
}
