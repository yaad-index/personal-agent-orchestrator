package codex

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yaad-index/personal-agent-orchestrator/internal/backend"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// toolsVersion is the Codex version builtinTools was taken from.
const toolsVersion = "Codex 0.179.0"

// builtinTools are Codex's built-in tools as of toolsVersion: those
// toolOverrides can switch off, and apply_patch, which it cannot.
var builtinTools = []string{
	"apply_patch", "exec_command", "request_user_input", "request_user_input_async",
	"update_plan", "view_image", "web_search", "write_stdin",
}

// BuiltinTools implements backend.ToolDisabler.
func (Adapter) BuiltinTools() []string { return builtinTools }

// ToolsVersion implements backend.ToolDisabler.
func (Adapter) ToolsVersion() string { return toolsVersion }

// PaoNeeds implements backend.ToolDisabler: Codex lists pao's tools itself.
func (Adapter) PaoNeeds() []string { return nil }

// sharedSwitches are the tools Codex turns off by one switch, so only
// together: the shell tool's two, and the two ways to ask the user.
var sharedSwitches = [][]string{
	{"exec_command", "write_stdin"},
	{"request_user_input", "request_user_input_async"},
}

// SharedSwitches implements backend.SwitchSharer.
func (Adapter) SharedSwitches() [][]string { return sharedSwitches }

// splitSwitch is the first shared switch a keep list splits: it keeps one of
// the switch's tools and not another, so turning the other off would turn
// the kept one off too.
func splitSwitch(off []string) ([]string, bool) {
	for _, group := range sharedSwitches {
		n := 0
		for _, t := range group {
			if slices.Contains(off, t) {
				n++
			}
		}
		if n > 0 && n < len(group) {
			return group, true
		}
	}
	return nil, false
}

// toolOverrides translates only switches that remove native tools from
// discovery. A hook denial alone would leave the tool visible (#657).
func toolOverrides(p core.Profile) (string, error) {
	var settings []string
	off, _ := backend.ToolsOff(p, Adapter{})
	if _, keeps := p.KeptTools(); keeps {
		if group, split := splitSwitch(off); split {
			return "", fmt.Errorf("codex turns %s off only together: keep all of them or none", strings.Join(group, " and "))
		}
	}
	for _, name := range off {
		switch name {
		case "exec_command", "write_stdin":
			if shellEnabled(p) {
				return "", fmt.Errorf("codex tools.disable %q conflicts with --enable shell_tool: remove the shell option to disable both exec_command and write_stdin", name)
			}
			settings = append(settings, "features.shell_tool=false")
		case "view_image":
			settings = append(settings, "features.view_image=false")
		case "request_user_input", "request_user_input_async":
			settings = append(settings, "tools.experimental_request_user_input.enabled=false")
		case "update_plan":
			settings = append(settings, "tools.update_plan.enabled=false")
		case "web_search":
			settings = append(settings, "web_search=disabled")
		default:
			if _, keeps := p.KeptTools(); keeps {
				return "", fmt.Errorf("codex cannot turn %q off, which this tools form would: keep it, or name what to turn off in tools.disable", name)
			}
			return "", fmt.Errorf("codex tools.disable cannot remove %q: supported names are exec_command, write_stdin, view_image, request_user_input, request_user_input_async, update_plan and web_search", name)
		}
	}
	if len(settings) == 0 {
		return "", nil
	}
	slices.Sort(settings)
	return " -c " + strings.Join(slices.Compact(settings), " -c "), nil
}

// Keep the effective CLI overrides with the generated launch configuration.
// An existing session predating this marker has no explicit exclusions.
const toolMarker = "# pao tools.disable"

func toolSettingsMatch(config []byte, p core.Profile) bool {
	flags, err := toolOverrides(p)
	if err != nil {
		return false
	}
	first, _, _ := strings.Cut(string(config), "\n")
	if flags == "" {
		return !strings.HasPrefix(first, toolMarker)
	}
	return first == toolMarker+flags
}
