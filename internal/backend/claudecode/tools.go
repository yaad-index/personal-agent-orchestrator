package claudecode

// toolsVersion is the Claude Code version builtinTools was taken from. To
// bump it, list the new version's built-in tools: --tools default in print
// mode names most of them in its init event, and AskUserQuestion,
// EnterPlanMode and ExitPlanMode are given only to an interactive session.
const toolsVersion = "Claude Code 2.1.354"

// builtinTools are Claude Code's built-in tools as of toolsVersion. Agent and
// Task name the same tool, as do KillShell and TaskStop: Claude Code takes
// either name.
var builtinTools = []string{
	"Agent", "AskUserQuestion", "Bash", "CronCreate", "CronDelete", "CronList",
	"Edit", "EndConversation", "EnterPlanMode", "EnterWorktree", "ExitPlanMode",
	"ExitWorktree", "Glob", "Grep", "KillShell", "ListAgents", "McpTaskCheck",
	"Monitor", "NotebookEdit", "PushNotification", "Read", "RemoteTrigger",
	"ReportFindings", "SavePlugin", "ScheduleWakeup", "SendMessage", "Skill",
	"Task", "TaskCreate", "TaskGet", "TaskList", "TaskStop", "TaskUpdate",
	"ToolSearch", "WebFetch", "WebSearch", "Workflow", "Write",
}

// paoNeeds are the built-in tools pao's own tools cannot be reached without:
// Claude Code loads MCP tools on demand through ToolSearch.
var paoNeeds = []string{"ToolSearch"}

// BuiltinTools implements backend.ToolDisabler.
func (Adapter) BuiltinTools() []string { return builtinTools }

// ToolsVersion implements backend.ToolDisabler.
func (Adapter) ToolsVersion() string { return toolsVersion }

// PaoNeeds implements backend.ToolDisabler.
func (Adapter) PaoNeeds() []string { return paoNeeds }
