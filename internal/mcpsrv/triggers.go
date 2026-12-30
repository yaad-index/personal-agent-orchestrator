package mcpsrv

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

// Triggers is the operator's triggers as a task-admin or node management agent may ask to set and
// fire them (ADR-0073). They decide, under the gate, what who may do: this
// package never decides for them.
type Triggers interface {
	ManageTriggers(context.Context, access.Subject, string, string, string) ([]trigger.Trigger, error)
	SetForOperator(ctx context.Context, who access.Subject, t trigger.Trigger) (trigger.Trigger, error)
	FireWithInput(ctx context.Context, who access.Subject, name string, in trigger.FireInput) (task.Task, error)
}

// WithTriggers offers the trigger tools to every subject.
func WithTriggers(t Triggers) Option { return func(s *Server) { s.triggers = t } }

// The trigger tools.
const (
	ToolManageNodeTriggers = "manage_node_triggers"
	ToolSetOperatorTrigger = "set_operator_trigger"
	ToolFireTrigger        = "fire_trigger"
)

// TriggerTools are the names of the trigger tools.
var TriggerTools = []string{ToolManageNodeTriggers, ToolSetOperatorTrigger, ToolFireTrigger}

type setTriggerInput struct {
	Checkout        string   `json:"checkout,omitempty" jsonschema:"Git ref to check out for a fresh run"`
	Priority        string   `json:"priority,omitempty" jsonschema:"queue priority for the created task, omitted to use the node default"`
	Secret          string   `json:"secret,omitempty" jsonschema:"name of a configured secret to attach (node-admin or node-root only)"`
	Name            string   `json:"name" jsonschema:"the trigger's name: lowercase letters, digits, '-' or '_'; a trigger of this name is replaced"`
	Signal          string   `json:"signal" jsonschema:"call (node-admin or node-root only), or manual, fired on demand, with an optional schedule (every, daily or weekly) that also fires it on its own; time is accepted too, and needs a schedule"`
	Every           string   `json:"every,omitempty" jsonschema:"an optional schedule: repeat at this interval, such as 6h, at least 1m"`
	Daily           string   `json:"daily,omitempty" jsonschema:"an optional schedule: once a day at this time, HH:MM, in the node's local time"`
	Weekly          string   `json:"weekly,omitempty" jsonschema:"an optional schedule: once a week on this day at this time, such as Sun 03:00"`
	Notify          string   `json:"notify,omitempty" jsonschema:"a reminder to send the operator in place of a task; leave the task fields out"`
	Level           string   `json:"level,omitempty" jsonschema:"a reminder's notice level: info, warn or error; warn when left out"`
	Title           string   `json:"title,omitempty" jsonschema:"the title of the task to create"`
	Description     string   `json:"description,omitempty" jsonschema:"what the task is to do"`
	Done            string   `json:"done,omitempty" jsonschema:"the task's definition of done"`
	How             string   `json:"how,omitempty" jsonschema:"the skill, tool or template it is done with"`
	Profile         string   `json:"profile,omitempty" jsonschema:"runtime profile name for this task"`
	Tags            []string `json:"tags,omitempty" jsonschema:"the tags of the agents that may run the task; none may be a task-admin tag"`
	Tools           []string `json:"tools,omitempty" jsonschema:"tools the task uses"`
	Scripts         []string `json:"scripts,omitempty" jsonschema:"scripts the task runs"`
	AllowDuplicates bool     `json:"allow_duplicates,omitempty" jsonschema:"allow multiple active tasks for the same target"`
	StillAsk        bool     `json:"still_ask,omitempty" jsonschema:"keep every call of each run going to the gate, even where it would run unattended"`
}

type triggerOutput struct {
	Trigger trigger.Trigger `json:"trigger"`
}

type fireTriggerInput struct {
	Title   string `json:"title,omitempty" jsonschema:"Node management only: task title for this run"`
	Target  string `json:"target,omitempty" jsonschema:"Node management only: duplicate target for this run"`
	Name    string `json:"name" jsonschema:"the name of the operator's manual or scheduled trigger"`
	Payload string `json:"payload,omitempty" jsonschema:"text for the task to read, as data after its description; it changes nothing else of the task"`
}

type fireTriggerOutput struct {
	// Task is the new task or the ID of an active duplicate; none for a reminder.
	Task *TaskInfo `json:"task,omitempty"`
}

func (s *Server) addTriggerTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: ToolManageNodeTriggers, Description: "Node management only. Every operation including list and show uses the default yellow management gate. List every template with runtime, show one by name, accept, resume, remove or rename (new_name). Rename retires history and call key. Protected template mutations require node-root."}, s.manageTriggers)
	notDestructive := false
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolSetOperatorTrigger,
		Description: "Only for an agent carrying a task-admin or node management tag: ask to make, or replace by its name, a trigger the operator owns: a manual, time or call signal, optionally with a schedule, and the task to create or a reminder to the operator. You need not hold the task's tags, but it may carry no task-admin tag. Only node-root can edit templates with node management tags. Only node-admin or node-root can attach a named secret or create or replace a call trigger. Editing never reveals or changes a key. Use manage_node_triggers to accept, resume, remove or rename. A replace keeps the trigger's history and does not resume a paused one. Every such set goes to the gate with the whole trigger and what it changes; an unanswered question refuses it. If a rule allowed it without asking, the trigger is unaccepted until the operator accepts it, and each task it fires meanwhile is not dispatched until the operator accepts that task.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.setOperatorTrigger)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolFireTrigger,
		Description: "Only for an agent carrying a task-admin or node management tag: ask to fire the operator's manual or scheduled trigger now, including a manual run of a call template for node managers, with an optional payload for the task to read. It makes the trigger's task, owned by the operator, or sends its reminder. A repeated target returns the active task ID with duplicate=true unless the template allows duplicates. Distinct tasks queue in order. You cannot fire a task carrying a node management tag. Every permitted firing goes to the gate; an unanswered question refuses it.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.fireTrigger)
}

func (s *Server) setOperatorTrigger(ctx context.Context, req *mcp.CallToolRequest, in setTriggerInput) (*mcp.CallToolResult, triggerOutput, error) {
	t := trigger.Trigger{
		Name:   in.Name,
		Signal: trigger.Signal{Kind: in.Signal, Every: in.Every, Daily: in.Daily, Weekly: in.Weekly},
		Notify: in.Notify,
		Level:  in.Level,
		Task: trigger.Spec{
			Priority: in.Priority, Title: in.Title, Description: in.Description, Done: in.Done, How: in.How, Profile: in.Profile, Tags: in.Tags,
			Attachments: task.Attachments{Checkout: in.Checkout, Secret: in.Secret, Tools: in.Tools, Scripts: in.Scripts}, StillAsk: in.StillAsk, AllowDuplicates: in.AllowDuplicates,
		},
	}
	got, err := s.triggers.SetForOperator(ctx, subject(req), t)
	if err != nil {
		return nil, triggerOutput{}, triggerError(err)
	}
	got.KeyHash = ""
	return nil, triggerOutput{Trigger: got}, nil
}

func (s *Server) fireTrigger(ctx context.Context, req *mcp.CallToolRequest, in fireTriggerInput) (*mcp.CallToolResult, fireTriggerOutput, error) {
	if in.Name == "" {
		return nil, fireTriggerOutput{}, errors.New("a name is required")
	}
	t, err := s.triggers.FireWithInput(ctx, subject(req), in.Name, trigger.FireInput{Title: in.Title, Target: in.Target, Payload: in.Payload})
	if err != nil {
		return nil, fireTriggerOutput{}, triggerError(err)
	}
	if t.ID == "" {
		return nil, fireTriggerOutput{}, nil
	}
	return nil, fireTriggerOutput{Task: &TaskInfo{Task: t, Folder: task.FolderOpen}}, nil
}

// triggerError keeps a gate denial recognisable as this package's own.
func triggerError(err error) error {
	if errors.Is(err, trigger.ErrDenied) {
		return errors.Join(ErrDenied, err)
	}
	return taskError(err)
}

type manageInput struct {
	Operation string `json:"operation" jsonschema:"list, show, accept, resume, remove or rename"`
	Name      string `json:"name,omitempty"`
	NewName   string `json:"new_name,omitempty"`
}
type manageOutput struct {
	Triggers []trigger.Trigger `json:"triggers"`
}

func (s *Server) manageTriggers(ctx context.Context, req *mcp.CallToolRequest, in manageInput) (*mcp.CallToolResult, manageOutput, error) {
	ts, err := s.triggers.ManageTriggers(ctx, subject(req), in.Operation, in.Name, in.NewName)
	if err != nil {
		return nil, manageOutput{}, triggerError(err)
	}
	return nil, manageOutput{Triggers: append([]trigger.Trigger{}, ts...)}, nil
}
