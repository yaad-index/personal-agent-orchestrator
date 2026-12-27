package mcpsrv

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

// Tasks is the task operations (ADR-0036). They decide, under the access matrix
// and the gate, what who may create and see: this package never decides for them.
type Tasks interface {
	Create(ctx context.Context, who access.Subject, n task.New) (task.Task, error)
	// CreateForOperator makes a task the operator owns, at a task-admin
	// agent's asking (ADR-0073).
	CreateForOperator(ctx context.Context, who access.Subject, n task.New) (task.Task, error)
	List(ctx context.Context, who access.Subject) ([]task.Entry, error)
	Get(ctx context.Context, who access.Subject, id string) (task.Entry, error)
	Report(ctx context.Context, who access.Subject, id string, r task.Report) (task.Task, error)
	Cancel(ctx context.Context, who access.Subject, id, reason string) (task.Task, error)
	Comment(ctx context.Context, who access.Subject, id, text string) (task.Task, error)
	EditTask(ctx context.Context, who access.Subject, id string, e task.Edit) (task.Task, error)
	Release(ctx context.Context, who access.Subject, id, reason string) (task.Task, error)
	// Promote turns a draft into an open task (ADR-0115 point 3).
	Promote(ctx context.Context, who access.Subject, id string) (task.Task, error)
	// PromoteForOperator is a task-admin agent's promoting a draft the
	// operator owns, at the level of creating the operator's task.
	PromoteForOperator(ctx context.Context, who access.Subject, id string) (task.Task, error)
}

// WithTasks offers the task tools to every subject.
func WithTasks(t Tasks) Option { return func(s *Server) { s.tasks = t } }

// WithReportTurn identifies the turn of an agent report, if supported.
func WithReportTurn(f func(string, map[string]any) string) Option {
	return func(s *Server) { s.reportTurn = f }
}

// The task tools.
const (
	ToolCreateTask  = "create_task"
	ToolListTasks   = "list_tasks"
	ToolGetTask     = "get_task"
	ToolReportTask  = "report_task"
	ToolCancelTask  = "cancel_task"
	ToolCommentTask = "comment_task"
	ToolEditTask    = "edit_task"
	ToolReleaseTask = "release_task"
	// ToolCreateOperatorTask is a task-admin agent's asking to create a task
	// the operator owns (ADR-0073).
	ToolCreateOperatorTask = "create_operator_task"
	// ToolPromoteTask turns a draft into an open task (ADR-0115).
	ToolPromoteTask = "promote_task"
	// ToolPromoteOperatorTask is a task-admin agent's asking to promote a
	// draft the operator owns (ADR-0115 point 3).
	ToolPromoteOperatorTask = "promote_operator_task"
)

// TaskTools are the names of the task tools.
var TaskTools = []string{ToolCreateTask, ToolListTasks, ToolGetTask, ToolReportTask, ToolCancelTask, ToolCommentTask, ToolEditTask, ToolReleaseTask, ToolCreateOperatorTask, ToolPromoteTask, ToolPromoteOperatorTask}

// TaskInfo is a task as a tool reports it.
type TaskInfo struct {
	task.Task
	Folder string `json:"folder" jsonschema:"the folder it is kept in: open, archive, or another"`
}

type createTaskInput struct {
	Title       string   `json:"title,omitempty" jsonschema:"a short one-line name for the task; a draft without one takes its description's first line"`
	Description string   `json:"description" jsonschema:"what to do"`
	Done        string   `json:"done,omitempty" jsonschema:"the definition of done: what the agent working it reports as met; required but on a draft"`
	How         string   `json:"how,omitempty" jsonschema:"the skill, tool or template it is done with"`
	Profile     string   `json:"profile,omitempty" jsonschema:"runtime profile name for this task"`
	Tags        []string `json:"tags,omitempty" jsonschema:"the tags of the agents that may run it; each must be a tag your own access reaches; required but on a draft"`
	Parent      string   `json:"parent,omitempty" jsonschema:"the id of the task this one is created from, such as the task a review reviews"`
	Tools       []string `json:"tools,omitempty" jsonschema:"tools the task uses; for a task an agent owns they are still bound by the running agent's own access and the gate"`
	Scripts     []string `json:"scripts,omitempty" jsonschema:"scripts the task runs"`
	Secret      string   `json:"secret,omitempty" jsonschema:"the NAME of a secret the run needs, never its value"`
	Checkout    string   `json:"checkout,omitempty" jsonschema:"a ref of the profile's repository the one-off's working directory checks out: a pull request's head (pull/<n>/head), a branch, a tag or a commit; the task then runs only on an agent started for it"`
	Priority    string   `json:"priority,omitempty" jsonschema:"one of the node's priorities, which orders the queue; left out, the node's default. A priority exempt from the budget is the operator's alone to give"`
	Draft       bool     `json:"draft,omitempty" jsonschema:"record it as a draft, never dispatched until it is promoted; a draft needs only a description, and done and tags may be filled in before promotion"`
}

type createOperatorTaskInput struct {
	Title       string   `json:"title,omitempty" jsonschema:"a short one-line name for the task; a draft without one takes its description's first line"`
	Description string   `json:"description" jsonschema:"what to do"`
	Done        string   `json:"done,omitempty" jsonschema:"the definition of done: what the agent working it reports as met; required but on a draft"`
	How         string   `json:"how,omitempty" jsonschema:"the skill, tool or template it is done with"`
	Profile     string   `json:"profile,omitempty" jsonschema:"runtime profile name for this task"`
	Tags        []string `json:"tags,omitempty" jsonschema:"the tags of the agents that may run it; you need not hold them, but none may be a task-admin tag"`
	Parent      string   `json:"parent,omitempty" jsonschema:"the id of a task you may see that this one is created from"`
	Tools       []string `json:"tools,omitempty" jsonschema:"tools the task uses"`
	Scripts     []string `json:"scripts,omitempty" jsonschema:"scripts the task runs"`
	Checkout    string   `json:"checkout,omitempty" jsonschema:"a ref of the profile's repository the one-off's working directory checks out: a pull request's head (pull/<n>/head), a branch, a tag or a commit; the task then runs only on an agent started for it"`
	StillAsk    bool     `json:"still_ask,omitempty" jsonschema:"keep every call of its run going to the gate, even where it would run unattended"`
	Priority    string   `json:"priority,omitempty" jsonschema:"one of the node's priorities, which orders the queue; left out, the node's default. A priority exempt from the budget is the operator's alone to give"`
	Draft       bool     `json:"draft,omitempty" jsonschema:"record it as a draft, never dispatched until it is promoted; a draft needs only a description"`
}

type promoteTaskInput struct {
	ID string `json:"id" jsonschema:"the draft's id"`
}

type taskOutput struct {
	Task TaskInfo `json:"task"`
}

type listTasksOutput struct {
	Tasks []TaskInfo `json:"tasks"`
}

type getTaskInput struct {
	ID string `json:"id" jsonschema:"the task's id"`
}

type reportTaskInput struct {
	ID      string `json:"id" jsonschema:"the task's id"`
	Status  string `json:"status,omitempty" jsonschema:"running, blocked, done or failed; done says the definition of done is met"`
	Comment string `json:"comment,omitempty" jsonschema:"a comment on the task"`
	Log     string `json:"log,omitempty" jsonschema:"a line for the task's log"`
}

type cancelTaskInput struct {
	ID     string `json:"id" jsonschema:"the task's id"`
	Reason string `json:"reason,omitempty" jsonschema:"why it is canceled"`
}

type commentTaskInput struct {
	ID      string `json:"id" jsonschema:"the task's id"`
	Comment string `json:"comment" jsonschema:"the comment, such as the answer to a question the agent working it asked"`
}

type editTaskInput struct {
	ID          string    `json:"id" jsonschema:"the task's id"`
	Title       *string   `json:"title,omitempty" jsonschema:"the new title, if it changes"`
	Description *string   `json:"description,omitempty" jsonschema:"the new description, if it changes"`
	Done        *string   `json:"done,omitempty" jsonschema:"the new definition of done, if it changes"`
	How         *string   `json:"how,omitempty" jsonschema:"the new how, if it changes"`
	Profile     *string   `json:"profile,omitempty" jsonschema:"runtime profile name for this task"`
	Tags        *[]string `json:"tags,omitempty" jsonschema:"a draft's new tags, if they change; a live task's tags are not edited"`
}

type releaseTaskInput struct {
	ID     string `json:"id" jsonschema:"the task's id"`
	Reason string `json:"reason,omitempty" jsonschema:"why it is released"`
}

func (s *Server) addTaskTools(srv *mcp.Server) {
	notDestructive := false
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolCreateTask,
		Description: "Create a task: a unit of work pao dispatches to an agent carrying its tags. It is created open and owned by you. Each tag must be one your own access reaches. Attach a secret by its name only, never its value. With draft, it is recorded but never dispatched until it is promoted with promote_task: a draft needs only a description. Creating is gated: you may be asked to wait for the operator.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.createTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolCreateOperatorTask,
		Description: "Only for an agent carrying a task-admin tag: ask to create a task the operator owns, as the operator's own work. It is checked as the operator's task, so you need not hold its tags, but it may carry no task-admin tag and no secret. Every such create goes to the gate with the whole task, and you may be asked to wait for the operator; an unanswered question refuses it. If a rule or mode allowed it without asking, the task starts unaccepted: it is not dispatched until the operator accepts it, and the operator may reject it instead. Use create_task for a task of your own. With draft, it is recorded but never dispatched until it is promoted.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.createOperatorTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolPromoteTask,
		Description: "Promote a draft you may cancel into an open task, dispatched as one created live is. It is checked then as a new task is: it needs a definition of done and tags, and its owner must hold its tags now; one that does not pass stays a draft and you are told why. A draft promoted by other than its owner starts unaccepted. Promoting is gated: you may be asked to wait for the operator. A draft the operator owns is promoted with promote_operator_task.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.promoteTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolPromoteOperatorTask,
		Description: "Only for an agent carrying a task-admin tag: ask to promote a draft the operator owns into an open task, as the operator's own work. It is gated as creating the operator's task is: you may be asked to wait for the operator, and an unanswered question refuses it. It is checked as promote_task checks, and starts unaccepted: its runs go to the gate until the operator accepts it, and if a rule or mode allowed it without asking it is not dispatched at all until the operator accepts it, and the operator may reject it instead.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.promoteOperatorTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolListTasks,
		Description: "List the tasks you may see, newest first: those you own, those assigned to you, and those whose tags your access reaches. An agent carrying a task-admin tag also sees every task the operator may see.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.listTasks)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolGetTask,
		Description: "Read one task by its id.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.getTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolReportTask,
		Description: "Report on a task you are working: set its status (running, blocked, done or failed), add a comment, add a log line, or several at once. Only the agent the task is assigned to may report. Reporting done is your word that its definition of done is met; the task then goes to the archive and takes no more reports.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.reportTask)
	destructive := true
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolCancelTask,
		Description: "Cancel a task you own that is not over, or, if you carry a task-admin tag, any task you may see that is not over. It goes to the archive with the reason, and its owner and assignee are told. Canceling is gated: you may be asked to wait for the operator.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, s.cancelTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolCommentTask,
		Description: "Comment on a task you may cancel that is not over: one you own, or, if you carry a task-admin tag, any task you may see. The comment goes into its log and to the agent working it, so it is how a blocked agent's question is answered; its status is left to that agent. Its owner is told. Commenting is gated: you may be asked to wait for the operator. The agent working a task reports with report_task instead.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.commentTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolEditTask,
		Description: "Edit the text of a task you may cancel that is not over: its title, description, definition of done or how, and, for a draft, its tags. Nothing else of it changes. The earlier text is kept in its log, the agent working it is told the new text, and its owner is told. Editing is gated: you may be asked to wait for the operator.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.editTask)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        ToolReleaseTask,
		Description: "Release a task you may cancel from the agent working it, to be dispatched afresh: it must have an assignee and not be paused. The agent is told to stop, and its owner is told. Releasing is gated: you may be asked to wait for the operator.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, s.releaseTask)
}

func (s *Server) commentTask(ctx context.Context, req *mcp.CallToolRequest, in commentTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	if in.ID == "" {
		return nil, taskOutput{}, errors.New("an id is required")
	}
	t, err := s.tasks.Comment(ctx, subject(req), in.ID, in.Comment)
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: t, Folder: folderOf(t)}}, nil
}

func (s *Server) editTask(ctx context.Context, req *mcp.CallToolRequest, in editTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	if in.ID == "" {
		return nil, taskOutput{}, errors.New("an id is required")
	}
	t, err := s.tasks.EditTask(ctx, subject(req), in.ID, task.Edit{Title: in.Title, Description: in.Description, Done: in.Done, How: in.How, Profile: in.Profile, Tags: in.Tags})
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: t, Folder: folderOf(t)}}, nil
}

func (s *Server) releaseTask(ctx context.Context, req *mcp.CallToolRequest, in releaseTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	if in.ID == "" {
		return nil, taskOutput{}, errors.New("an id is required")
	}
	t, err := s.tasks.Release(ctx, subject(req), in.ID, in.Reason)
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: t, Folder: folderOf(t)}}, nil
}

func (s *Server) reportTask(ctx context.Context, req *mcp.CallToolRequest, in reportTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	if in.ID == "" {
		return nil, taskOutput{}, errors.New("an id is required")
	}
	who := subject(req)
	report := task.Report{Status: task.Status(in.Status), Comment: in.Comment, Log: in.Log}
	if s.reportTurn != nil && who.Kind == access.KindAgent && req.Params != nil {
		report.Turn = s.reportTurn(who.Name, req.Params.Meta)
	}
	t, err := s.tasks.Report(ctx, who, in.ID, report)
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: t, Folder: folderOf(t)}}, nil
}

func (s *Server) cancelTask(ctx context.Context, req *mcp.CallToolRequest, in cancelTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	if in.ID == "" {
		return nil, taskOutput{}, errors.New("an id is required")
	}
	t, err := s.tasks.Cancel(ctx, subject(req), in.ID, in.Reason)
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: t, Folder: folderOf(t)}}, nil
}

// folderOf is the folder a task just written is kept in.
func folderOf(t task.Task) string {
	if t.Status.Terminal() {
		return task.FolderArchive
	}
	return task.FolderOpen
}

func (s *Server) createTask(ctx context.Context, req *mcp.CallToolRequest, in createTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	t, err := s.tasks.Create(ctx, subject(req), task.New{
		Title: in.Title, Description: in.Description, Done: in.Done, How: in.How, Profile: in.Profile, Tags: in.Tags, Parent: in.Parent,
		Attachments: task.Attachments{Tools: in.Tools, Scripts: in.Scripts, Secret: in.Secret, Checkout: in.Checkout}, Priority: in.Priority, Draft: in.Draft,
	})
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: t, Folder: task.FolderOpen}}, nil
}

func (s *Server) createOperatorTask(ctx context.Context, req *mcp.CallToolRequest, in createOperatorTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	t, err := s.tasks.CreateForOperator(ctx, subject(req), task.New{
		Title: in.Title, Description: in.Description, Done: in.Done, How: in.How, Profile: in.Profile, Tags: in.Tags, Parent: in.Parent,
		Attachments: task.Attachments{Tools: in.Tools, Scripts: in.Scripts, Checkout: in.Checkout}, StillAsk: in.StillAsk, Priority: in.Priority, Draft: in.Draft,
	})
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: t, Folder: task.FolderOpen}}, nil
}

func (s *Server) promoteTask(ctx context.Context, req *mcp.CallToolRequest, in promoteTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	return s.promote(ctx, req, in, s.tasks.Promote)
}

func (s *Server) promoteOperatorTask(ctx context.Context, req *mcp.CallToolRequest, in promoteTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	return s.promote(ctx, req, in, s.tasks.PromoteForOperator)
}

func (s *Server) promote(ctx context.Context, req *mcp.CallToolRequest, in promoteTaskInput, do func(context.Context, access.Subject, string) (task.Task, error)) (*mcp.CallToolResult, taskOutput, error) {
	if in.ID == "" {
		return nil, taskOutput{}, errors.New("an id is required")
	}
	t, err := do(ctx, subject(req), in.ID)
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: t, Folder: task.FolderOpen}}, nil
}

func (s *Server) listTasks(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, listTasksOutput, error) {
	es, err := s.tasks.List(ctx, subject(req))
	out := listTasksOutput{Tasks: []TaskInfo{}}
	for _, e := range es {
		out.Tasks = append(out.Tasks, TaskInfo{Task: e.Task, Folder: e.Folder})
	}
	return nil, out, taskError(err)
}

func (s *Server) getTask(ctx context.Context, req *mcp.CallToolRequest, in getTaskInput) (*mcp.CallToolResult, taskOutput, error) {
	if in.ID == "" {
		return nil, taskOutput{}, errors.New("an id is required")
	}
	e, err := s.tasks.Get(ctx, subject(req), in.ID)
	if err != nil {
		return nil, taskOutput{}, taskError(err)
	}
	return nil, taskOutput{Task: TaskInfo{Task: e.Task, Folder: e.Folder}}, nil
}

// taskError keeps a gate denial recognisable as this package's own.
func taskError(err error) error {
	if errors.Is(err, task.ErrDenied) {
		return errors.Join(ErrDenied, err)
	}
	return err
}
