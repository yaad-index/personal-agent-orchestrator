package mcpsrv

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/trigger"
)

type fakeTasks struct {
	calls *[]string
	news  *[]task.New
	err   error
}

func (f fakeTasks) Create(_ context.Context, who access.Subject, n task.New) (task.Task, error) {
	*f.calls = append(*f.calls, "create "+who.String())
	*f.news = append(*f.news, n)
	if f.err != nil {
		return task.Task{}, f.err
	}
	return task.Task{ID: "t-20261121-183000-abcdef", Title: n.Title, Tags: n.Tags, Owner: who.String(), Status: task.Open}, nil
}

func (f fakeTasks) CreateForOperator(_ context.Context, who access.Subject, n task.New) (task.Task, error) {
	*f.calls = append(*f.calls, "create for the operator "+who.String())
	*f.news = append(*f.news, n)
	if f.err != nil {
		return task.Task{}, f.err
	}
	return task.Task{ID: "t-20261121-183000-abcdef", Title: n.Title, Tags: n.Tags, Owner: "operator", Maker: who.String(), Status: task.Open}, nil
}

func (f fakeTasks) List(_ context.Context, who access.Subject) ([]task.Entry, error) {
	*f.calls = append(*f.calls, "list "+who.String())
	return []task.Entry{{Task: task.Task{ID: "t-20261121-183000-abcdef", Title: "x"}, Folder: task.FolderArchive}}, f.err
}

func (f fakeTasks) Get(_ context.Context, who access.Subject, id string) (task.Entry, error) {
	*f.calls = append(*f.calls, "get "+who.String()+" "+id)
	if f.err != nil {
		return task.Entry{}, f.err
	}
	return task.Entry{Task: task.Task{ID: id, Title: "x"}, Folder: task.FolderOpen}, nil
}

func (f fakeTasks) Report(_ context.Context, who access.Subject, id string, r task.Report) (task.Task, error) {
	*f.calls = append(*f.calls, "report "+who.String()+" "+id+" "+string(r.Status)+" "+r.Comment+" "+r.Log)
	if f.err != nil {
		return task.Task{}, f.err
	}
	return task.Task{ID: id, Status: r.Status}, nil
}

func (f fakeTasks) Cancel(_ context.Context, who access.Subject, id, reason string) (task.Task, error) {
	*f.calls = append(*f.calls, "cancel "+who.String()+" "+id+" "+reason)
	if f.err != nil {
		return task.Task{}, f.err
	}
	return task.Task{ID: id, Status: task.Canceled}, nil
}

func (f fakeTasks) Comment(_ context.Context, who access.Subject, id, text string) (task.Task, error) {
	*f.calls = append(*f.calls, "comment "+who.String()+" "+id+" "+text)
	return task.Task{ID: id, Status: task.Blocked}, f.err
}

func (f fakeTasks) EditTask(_ context.Context, who access.Subject, id string, e task.Edit) (task.Task, error) {
	var set []string
	for _, p := range []*string{e.Title, e.Description, e.Done, e.How} {
		if p == nil {
			set = append(set, "-")
			continue
		}
		set = append(set, *p)
	}
	if e.Tags != nil {
		set = append(set, "tags="+strings.Join(*e.Tags, ","))
	}
	*f.calls = append(*f.calls, "edit "+who.String()+" "+id+" "+strings.Join(set, "|"))
	return task.Task{ID: id, Status: task.Running}, f.err
}

func (f fakeTasks) Release(_ context.Context, who access.Subject, id, reason string) (task.Task, error) {
	*f.calls = append(*f.calls, "release "+who.String()+" "+id+" "+reason)
	return task.Task{ID: id, Status: task.Open}, f.err
}

func (f fakeTasks) Promote(_ context.Context, who access.Subject, id string) (task.Task, error) {
	*f.calls = append(*f.calls, "promote "+who.String()+" "+id)
	return task.Task{ID: id, Status: task.Open}, f.err
}

func (f fakeTasks) PromoteForOperator(_ context.Context, who access.Subject, id string) (task.Task, error) {
	*f.calls = append(*f.calls, "promote for the operator "+who.String()+" "+id)
	return task.Task{ID: id, Owner: "operator", Status: task.Open}, f.err
}

func newFakeTasks() fakeTasks { return fakeTasks{calls: &[]string{}, news: &[]task.New{}} }

func TestTheTaskToolsAreOfferedWithTasks(t *testing.T) {
	res := staticResolver{"b": access.Agent("boss"), "op": access.Operator}
	url := serve(t, sampleOps, res, WithTasks(newFakeTasks()))
	for _, who := range []string{"b", "op"} {
		got := listed(t, connect(t, url, who))
		for _, name := range TaskTools {
			assert.Contains(t, got, name, who)
		}
	}

	url = serve(t, sampleOps, res)
	for _, name := range TaskTools {
		assert.NotContains(t, listed(t, connect(t, url, "b")), name, "no task service, no task tools")
	}
}

func TestTheTaskToolsCallTheServiceAsTheResolvedSubject(t *testing.T) {
	ft := newFakeTasks()
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTasks(ft))
	cs := connect(t, url, "b")

	out := structured[taskOutput](t, cs, ToolCreateTask, map[string]any{
		"title": "Weekly report", "description": "Write it.", "done": "Posted.", "tags": []string{"reports"},
		"how": "skill: report", "parent": "t-20261121-000000-000000", "tools": []string{"Read"}, "scripts": []string{"s.sh"}, "secret": "report-api", "priority": "low",
	})
	assert.Equal(t, "agent:boss", out.Task.Owner)
	assert.Equal(t, task.FolderOpen, out.Task.Folder)
	assert.Equal(t, []task.New{{Title: "Weekly report", Description: "Write it.", Done: "Posted.", How: "skill: report", Tags: []string{"reports"}, Parent: "t-20261121-000000-000000",
		Attachments: task.Attachments{Tools: []string{"Read"}, Scripts: []string{"s.sh"}, Secret: "report-api"}, Priority: "low"}}, *ft.news)

	list := structured[listTasksOutput](t, cs, ToolListTasks, nil)
	require.Len(t, list.Tasks, 1)
	assert.Equal(t, task.FolderArchive, list.Tasks[0].Folder)
	got := structured[taskOutput](t, cs, ToolGetTask, map[string]any{"id": "t-20261121-183000-abcdef"})
	assert.Equal(t, "t-20261121-183000-abcdef", got.Task.ID)
	assert.Equal(t, []string{"create agent:boss", "list agent:boss", "get agent:boss t-20261121-183000-abcdef"}, *ft.calls)

	isErr, text := toolText(t, cs, ToolGetTask, map[string]any{"id": ""})
	assert.True(t, isErr)
	assert.Contains(t, text, "an id is required")
}

func TestATaskServiceErrorIsAToolErrorAndADenialStaysADenial(t *testing.T) {
	ft := newFakeTasks()
	ft.err = errors.Join(task.ErrDenied, errors.New("operator said no"))
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTasks(ft))
	cs := connect(t, url, "b")
	isErr, text := toolText(t, cs, ToolCreateTask, map[string]any{"title": "x", "description": "y", "done": "z", "tags": []string{"r"}})
	assert.True(t, isErr)
	assert.Contains(t, text, "operator said no")
	assert.True(t, errors.Is(taskError(ft.err), ErrDenied))
}

func TestTheGateRulesReadTaskReadsAsLowRiskAndLetTheTaskToolsThroughTheHook(t *testing.T) {
	rules := GateRules(DefaultServerName)
	assert.Contains(t, rules, gate.Rule{Tool: task.ActionList, Risk: gate.RiskRead})
	assert.Contains(t, rules, gate.Rule{Tool: task.ActionRead, Risk: gate.RiskRead})
	for _, r := range rules {
		assert.NotEqual(t, task.ActionCreate, r.Tool, "creating a task is not classified, so it is asked")
	}
	for _, name := range TaskTools {
		assert.Contains(t, rules, gate.Rule{Tool: "mcp__pao__" + name, Effect: gate.EffectAllow}, name)
	}
}

func TestReportAndCancelCallTheServiceAndSayWhereTheTaskIsKept(t *testing.T) {
	ft := newFakeTasks()
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTasks(ft))
	cs := connect(t, url, "b")
	id := "t-20261121-183000-abcdef"

	running := structured[taskOutput](t, cs, ToolReportTask, map[string]any{"id": id, "status": "running", "comment": "on it", "log": "step 1"})
	assert.Equal(t, task.FolderOpen, running.Task.Folder)
	done := structured[taskOutput](t, cs, ToolReportTask, map[string]any{"id": id, "status": "done"})
	assert.Equal(t, task.FolderArchive, done.Task.Folder, "a task that is over is in the archive")
	canceled := structured[taskOutput](t, cs, ToolCancelTask, map[string]any{"id": id, "reason": "not needed"})
	assert.Equal(t, task.FolderArchive, canceled.Task.Folder)
	assert.Equal(t, []string{
		"report agent:boss " + id + " running on it step 1",
		"report agent:boss " + id + " done  ",
		"cancel agent:boss " + id + " not needed",
	}, *ft.calls)

	for _, tool := range []string{ToolReportTask, ToolCancelTask} {
		isErr, text := toolText(t, cs, tool, map[string]any{"id": ""})
		assert.True(t, isErr, tool)
		assert.Contains(t, text, "an id is required", tool)
	}
}

// TestCommentEditAndReleaseCallTheServiceAsTheResolvedSubject: each passes
// what it was given, an edit only the fields set (ADR-0072).
func TestCommentEditAndReleaseCallTheServiceAsTheResolvedSubject(t *testing.T) {
	ft := newFakeTasks()
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTasks(ft))
	cs := connect(t, url, "b")
	id := "t-20261121-183000-abcdef"

	got := structured[taskOutput](t, cs, ToolCommentTask, map[string]any{"id": id, "comment": "use the staging bucket"})
	assert.Equal(t, task.FolderOpen, got.Task.Folder)
	structured[taskOutput](t, cs, ToolEditTask, map[string]any{"id": id, "description": "new", "how": ""})
	structured[taskOutput](t, cs, ToolReleaseTask, map[string]any{"id": id, "reason": "stuck"})
	assert.Equal(t, []string{
		"comment agent:boss " + id + " use the staging bucket",
		"edit agent:boss " + id + " -|new|-|",
		"release agent:boss " + id + " stuck",
	}, *ft.calls)

	for tool, args := range map[string]map[string]any{
		ToolCommentTask: {"id": "", "comment": "x"},
		ToolEditTask:    {"id": ""},
		ToolReleaseTask: {"id": ""},
	} {
		isErr, text := toolText(t, cs, tool, args)
		assert.True(t, isErr, tool)
		assert.Contains(t, text, "an id is required", tool)
	}
}

func TestCommentEditAndReleaseAreAsked(t *testing.T) {
	for _, r := range GateRules(DefaultServerName) {
		for _, action := range []string{task.ActionComment, task.ActionEdit, task.ActionRelease, task.ActionAccept} {
			assert.NotEqual(t, action, r.Tool, "not classified, so it is asked")
		}
	}
}

func TestAReportNeedsNoQuestionButACancelIsAsked(t *testing.T) {
	rules := GateRules(DefaultServerName)
	assert.Contains(t, rules, gate.Rule{Tool: task.ActionReport, Effect: gate.EffectAllow})
	for _, r := range rules {
		assert.NotEqual(t, task.ActionCancel, r.Tool, "canceling is not classified, so it is asked")
	}
}

// TestCreateOperatorTaskCallsTheServiceAsTheResolvedSubject: it passes what
// it was given and has no secret to pass (ADR-0073 point 3).
func TestCreateOperatorTaskCallsTheServiceAsTheResolvedSubject(t *testing.T) {
	ft := newFakeTasks()
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTasks(ft))
	cs := connect(t, url, "b")
	out := structured[taskOutput](t, cs, ToolCreateOperatorTask, map[string]any{
		"title": "Renew the insurance", "description": "Renew it.", "done": "Renewed.", "tags": []string{"home"},
		"how": "skill: home", "parent": "t-20261121-000000-000000", "tools": []string{"Read"}, "scripts": []string{"s.sh"}, "still_ask": true, "priority": "normal",
	})
	assert.Equal(t, "operator", out.Task.Owner)
	assert.Equal(t, "agent:boss", out.Task.Maker)
	assert.Equal(t, task.FolderOpen, out.Task.Folder)
	assert.Equal(t, []string{"create for the operator agent:boss"}, *ft.calls)
	assert.Equal(t, []task.New{{Title: "Renew the insurance", Description: "Renew it.", Done: "Renewed.", How: "skill: home", Tags: []string{"home"}, Parent: "t-20261121-000000-000000",
		Attachments: task.Attachments{Tools: []string{"Read"}, Scripts: []string{"s.sh"}}, StillAsk: true, Priority: "normal"}}, *ft.news)

	isErr, _ := toolText(t, cs, ToolCreateOperatorTask, map[string]any{"title": "x", "description": "y", "done": "z", "tags": []string{"r"}, "secret": "bank"})
	assert.True(t, isErr, "the tool takes no secret")
}

func TestTheOperatorsCreatesAreAsked(t *testing.T) {
	for _, r := range GateRules(DefaultServerName) {
		assert.NotEqual(t, task.ActionCreateForOperator, r.Tool, "not classified, so it is asked")
	}
}

// TestDraftsArePassedOnAndPromotedAsTheResolvedSubject pins ADR-0115 points 3
// and 5 at the tools: create_task and create_operator_task pass draft on, an
// edit passes a draft's tags, and each promote tool calls its own service
// operation, so an operator's draft is promoted only under its own action.
func TestDraftsArePassedOnAndPromotedAsTheResolvedSubject(t *testing.T) {
	ft := newFakeTasks()
	url := serve(t, sampleOps, staticResolver{"b": access.Agent("boss")}, WithTasks(ft))
	cs := connect(t, url, "b")
	id := "t-20261121-183000-abcdef"

	structured[taskOutput](t, cs, ToolCreateTask, map[string]any{"description": "An idea.", "draft": true})
	structured[taskOutput](t, cs, ToolCreateOperatorTask, map[string]any{"description": "The operator's idea.", "draft": true})
	assert.Equal(t, []task.New{{Description: "An idea.", Draft: true}, {Description: "The operator's idea.", Draft: true}}, *ft.news)

	structured[taskOutput](t, cs, ToolEditTask, map[string]any{"id": id, "tags": []string{"r", "s"}})
	got := structured[taskOutput](t, cs, ToolPromoteTask, map[string]any{"id": id})
	assert.Equal(t, task.FolderOpen, got.Task.Folder)
	structured[taskOutput](t, cs, ToolPromoteOperatorTask, map[string]any{"id": id})
	assert.Equal(t, []string{
		"create agent:boss",
		"create for the operator agent:boss",
		"edit agent:boss " + id + " -|-|-|-|tags=r,s",
		"promote agent:boss " + id,
		"promote for the operator agent:boss " + id,
	}, *ft.calls)

	for _, tool := range []string{ToolPromoteTask, ToolPromoteOperatorTask} {
		isErr, text := toolText(t, cs, tool, map[string]any{"id": ""})
		assert.True(t, isErr, tool)
		assert.Contains(t, text, "an id is required", tool)
	}
}

func TestPromotionsAreAsked(t *testing.T) {
	for _, r := range GateRules(DefaultServerName) {
		assert.NotEqual(t, task.ActionPromote, r.Tool, "not classified, so it is asked")
		assert.NotEqual(t, task.ActionPromoteForOperator, r.Tool, "not classified, so it is asked")
	}
}

func TestCreationToolsExplainRejectedInputs(t *testing.T) {
	svc := &task.Service{Store: &task.Store{Root: t.TempDir()}, Carries: func(string) []string { return []string{"manage"} }, TaskAdmin: func(tag string) bool { return tag == "manage" }}
	engine := &trigger.Engine{Tasks: svc, Store: &trigger.Store{Dir: t.TempDir()}}
	url := serve(t, sampleOps, staticResolver{"a": access.Agent("worker")}, WithTasks(svc), WithTriggers(engine))
	cs := connect(t, url, "a")
	args := map[string]any{"profile": "writer", "title": "Report", "description": "Write it.", "done": "Posted.", "tags": []string{"reports", "review", "files"}}
	failed, msg := toolText(t, cs, ToolCreateTask, args)
	require.True(t, failed)
	assert.Contains(t, msg, `does not hold tag "reports"`)
	assert.NotContains(t, msg, "task not found")
	args["parent"] = "t-20991231-000000-000000"
	failed, msg = toolText(t, cs, ToolCreateOperatorTask, args)
	require.True(t, failed)
	assert.Contains(t, msg, args["parent"])
	assert.Contains(t, msg, "omit parent")
	delete(args, "parent")
	args["name"] = "weekly"
	args["signal"] = "manual"
	args["tags"] = []string{"manage"}
	failed, msg = toolText(t, cs, ToolSetOperatorTrigger, args)
	require.True(t, failed)
	assert.Contains(t, msg, `tag "manage"`)
	assert.Contains(t, msg, "Remove this task-admin tag")
}
