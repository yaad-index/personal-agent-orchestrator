package webui_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/action"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/harvest"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/userapi"
)

// jsonFields are the JSON names a Go type sends, embedded structs flattened.
func jsonFields(t reflect.Type) map[string]bool {
	out := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous {
			for k := range jsonFields(f.Type) {
				out[k] = true
			}
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "" && name != "-" {
			out[name] = true
		}
	}
	return out
}

// tsFields are the fields a TypeScript interface in src declares.
func tsFields(t *testing.T, src, name string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?s)export interface ` + name + `(?: extends \w+)? \{(.*?)\n\}`).FindStringSubmatch(src)
	require.NotNil(t, m, "interface %s", name)
	var out []string
	for _, line := range strings.Split(m[1], "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		field, _, ok := strings.Cut(line, ":")
		require.True(t, ok, "%s: %q", name, line)
		out = append(out, strings.TrimSuffix(field, "?"))
	}
	return out
}

// Every field the UI reads of the node's JSON is one the node sends: a field
// the node does not send reads as undefined in the page and shows wrongly
// (the budget once showed "NaN%" this way).
func TestTheUIReadsOnlyFieldsTheNodeSends(t *testing.T) {
	checkFields(t, "api.ts", adminShapes())
	// Every interface of the user UI is registered, even one the admin
	// API also sends.
	checkFields(t, "userApi.ts", userShapes())
}

func checkFields(t *testing.T, file string, shapes map[string]reflect.Type) {
	t.Helper()
	b, err := os.ReadFile("../../ui/src/lib/" + file)
	require.NoError(t, err)
	src := string(b)
	if file == "userApi.ts" {
		for _, match := range regexp.MustCompile(`export interface (\w+)`).FindAllStringSubmatch(src, -1) {
			assert.Contains(t, shapes, match[1], "register the user response shape")
		}
	}
	for ts, goType := range shapes {
		sent := jsonFields(goType)
		for _, f := range tsFields(t, src, ts) {
			assert.True(t, sent[f], "%s %s.%s is not a field %s sends", file, ts, f, goType.Name())
		}
	}
}

func userShapes() map[string]reflect.Type {
	return map[string]reflect.Type{
		"Session":       reflect.TypeFor[userapi.SessionJSON](),
		"MyAgent":       reflect.TypeFor[userapi.AgentJSON](),
		"LaunchProfile": reflect.TypeFor[apitypes.LaunchProfileJSON](),
		"HeldTag":       reflect.TypeFor[apitypes.TagJSON](),
		"LaunchOptions": reflect.TypeFor[userapi.LaunchJSON](),
		"Conversation":  reflect.TypeFor[userapi.ConversationJSON](),
		"TaskLogEntry":  reflect.TypeFor[task.LogEntry](),
		"MyTask":        reflect.TypeFor[apitypes.TaskJSON](),
		"Question":      reflect.TypeFor[apitypes.QuestionJSON](),
	}
}

func adminShapes() map[string]reflect.Type {
	return map[string]reflect.Type{
		"BudgetWindow":       reflect.TypeFor[apitypes.BudgetWindowJSON](),
		"Budget":             reflect.TypeFor[apitypes.BudgetJSON](),
		"NodeInfo":           reflect.TypeFor[apitypes.NodeJSON](),
		"Agent":              reflect.TypeFor[apitypes.NodeAgentJSON](),
		"ProfileFile":        reflect.TypeFor[apitypes.TemplateJSON](),
		"Bundle":             reflect.TypeFor[apitypes.BundleJSON](),
		"ExecScope":          reflect.TypeFor[apitypes.ExecJSON](),
		"TagMount":           reflect.TypeFor[apitypes.MountJSON](),
		"ExecAllow":          reflect.TypeFor[action.Allow](),
		"ExecDeny":           reflect.TypeFor[action.Deny](),
		"Fence":              reflect.TypeFor[apitypes.FenceJSON](),
		"TagGroup":           reflect.TypeFor[apitypes.TagGroupJSON](),
		"ToolMatch":          reflect.TypeFor[apitypes.ToolMatchJSON](),
		"TaskRef":            reflect.TypeFor[apitypes.TaskRefJSON](),
		"LaunchProfile":      reflect.TypeFor[apitypes.LaunchProfileJSON](),
		"Spawned":            reflect.TypeFor[apitypes.SpawnJSON](),
		"KillResult":         reflect.TypeFor[apitypes.KillJSON](),
		"Task":               reflect.TypeFor[apitypes.TaskJSON](),
		"TaskLogEntry":       reflect.TypeFor[task.LogEntry](),
		"TaskAttachments":    reflect.TypeFor[task.Attachments](),
		"NewTask":            reflect.TypeFor[apitypes.NewTaskJSON](),
		"Channel":            reflect.TypeFor[apitypes.ChannelJSON](),
		"Binding":            reflect.TypeFor[apitypes.StandingJSON](),
		"BindingList":        reflect.TypeFor[apitypes.StandingListJSON](),
		"ChannelDefault":     reflect.TypeFor[apitypes.DefaultJSON](),
		"ChannelDefaults":    reflect.TypeFor[apitypes.DefaultsJSON](),
		"DefaultChange":      reflect.TypeFor[apitypes.DefaultChangeJSON](),
		"Harvest":            reflect.TypeFor[harvest.Manifest](),
		"HarvestFile":        reflect.TypeFor[harvest.File](),
		"HarvestSkip":        reflect.TypeFor[harvest.Skip](),
		"Rejected":           reflect.TypeFor[apitypes.RejectedJSON](),
		"Question":           reflect.TypeFor[apitypes.QuestionJSON](),
		"WatchLine":          reflect.TypeFor[apitypes.WatchLineJSON](),
		"ChannelConfig":      reflect.TypeFor[apitypes.ChannelConfigJSON](),
		"GroupConfig":        reflect.TypeFor[apitypes.GroupConfigJSON](),
		"TopicConfig":        reflect.TypeFor[apitypes.TopicConfigJSON](),
		"CredentialStatus":   reflect.TypeFor[apitypes.CredentialStatusJSON](),
		"ChannelConfigEntry": reflect.TypeFor[apitypes.ChannelConfigEntryJSON](),
		"ChannelConfigList":  reflect.TypeFor[apitypes.ChannelConfigListJSON](),
	}
}

// The page shows what the node sends as text, never as markup: much of it is
// written by agents or by strangers (a rejected inbound's payload, a harvested
// file's name), and markup from it would run with the operator's session.
func TestThePageNeverRendersMarkupItWasSent(t *testing.T) {
	err := filepath.WalkDir("../../ui/src", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, never := range []string{"{@html", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
			assert.NotContains(t, string(b), never, p)
		}
		return nil
	})
	require.NoError(t, err)
}
