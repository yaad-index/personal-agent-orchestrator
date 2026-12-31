package main

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
)

var sampleTask = apitypes.TaskJSON{Folder: "open", Task: task.Task{
	ID: "t-20261121-183000-abcdef", Title: "Weekly report", Description: "Write it.", Done: "Posted.", Tags: []string{"reports", "team"},
	Owner: "operator", Status: task.Open, Attachments: task.Attachments{Secret: "report-api"},
	Created: time.Date(2026, 11, 21, 18, 30, 0, 0, time.UTC), Updated: time.Date(2026, 11, 21, 18, 30, 0, 0, time.UTC),
}}

func TestTasksListShowsEachTask(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, []apitypes.TaskJSON{sampleTask}) })
	var out bytes.Buffer
	require.NoError(t, TasksListCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Equal(t, "GET /v1/tasks", s.path)
	assert.Regexp(t, `t-20261121-183000-abcdef\s+open\s+open\s+reports,team\s+-\s+Weekly report`, out.String())
}

func TestTasksListWithNoneSaysSo(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, []apitypes.TaskJSON{}) })
	var out bytes.Buffer
	require.NoError(t, TasksListCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Equal(t, "no tasks\n", out.String())
}

func TestTasksShowPrintsTheTask(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, sampleTask) })
	var out bytes.Buffer
	require.NoError(t, TasksShowCmd{NodeFlags: s.flags(t), ID: sampleTask.ID}.run(&out))
	assert.Equal(t, "GET /v1/tasks/"+sampleTask.ID, s.path)
	assert.Contains(t, out.String(), "secret:      report-api")
	assert.Contains(t, out.String(), "Write it.\n\ndone when: Posted.")
	assert.NotContains(t, out.String(), "assignee:", "an empty field is left out")
}

func TestTasksCreateSendsTheTask(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 201, sampleTask) })
	var out bytes.Buffer
	require.NoError(t, TasksCreateCmd{NodeFlags: s.flags(t), Title: "Weekly report", Description: "Write it.", Done: "Posted.", Tag: []string{"reports", "team"}, Secret: "report-api", Channel: "updates", Checkout: "pull/7/head", Tool: []string{"Read"}}.run(&out))
	assert.Equal(t, "POST /v1/tasks", s.path)
	assert.JSONEq(t, `{"output_channel":"updates","title":"Weekly report","description":"Write it.","done":"Posted.","tags":["reports","team"],"attachments":{"tools":["Read"],"secret":"report-api","checkout":"pull/7/head"}}`, s.body)
	assert.Equal(t, sampleTask.ID+"\n", out.String())
}

func TestTasksCancelSendsTheReason(t *testing.T) {
	canceled := sampleTask
	canceled.Status, canceled.Folder = task.Canceled, "archive"
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, canceled) })
	var out bytes.Buffer
	require.NoError(t, TasksCancelCmd{NodeFlags: s.flags(t), ID: sampleTask.ID, Reason: "not needed"}.run(&out))
	assert.Equal(t, "POST /v1/tasks/"+sampleTask.ID+"/cancel", s.path)
	assert.JSONEq(t, `{"reason":"not needed"}`, s.body)
	assert.Equal(t, sampleTask.ID+" canceled\n", out.String())
}

func TestTasksShowPrintsTheLog(t *testing.T) {
	withLog := sampleTask
	withLog.Dropped = 2
	withLog.Log = []task.LogEntry{
		{At: sampleTask.Created, By: "agent:bee", Kind: task.EntryComment, Text: "starting"},
		{At: sampleTask.Created, By: "agent:bee", Kind: task.EntryStatus, Status: task.Done},
	}
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, withLog) })
	var out bytes.Buffer
	require.NoError(t, TasksShowCmd{NodeFlags: s.flags(t), ID: sampleTask.ID}.run(&out))
	assert.Contains(t, out.String(), "(2 earlier entries let go)")
	assert.Contains(t, out.String(), "2026-11-21T18:30:00Z  agent:bee  comment: starting")
	assert.Contains(t, out.String(), "2026-11-21T18:30:00Z  agent:bee  status done\n")
}

func TestTasksResumeAsksForTheTask(t *testing.T) {
	open := sampleTask
	open.Status = task.Open
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, open) })
	var out bytes.Buffer
	require.NoError(t, TasksResumeCmd{NodeFlags: s.flags(t), ID: sampleTask.ID}.run(&out))
	assert.Equal(t, "POST /v1/tasks/"+sampleTask.ID+"/resume", s.path)
	assert.Equal(t, sampleTask.ID+" open\n", out.String())
}

func TestTasksCreateSendsStillAsk(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 201, sampleTask) })
	var out bytes.Buffer
	require.NoError(t, TasksCreateCmd{NodeFlags: s.flags(t), Title: "Lights", Description: "Off at night.", Done: "Off.", Tag: []string{"ha"}, StillAsk: true}.run(&out))
	assert.JSONEq(t, `{"title":"Lights","description":"Off at night.","done":"Off.","tags":["ha"],"still_ask":true}`, s.body)
	out.Reset()
	require.NoError(t, TasksCreateCmd{NodeFlags: s.flags(t), Title: "Lights", Description: "Off at night.", Done: "Off.", Tag: []string{"ha"}, Priority: "high"}.run(&out))
	assert.JSONEq(t, `{"title":"Lights","description":"Off at night.","done":"Off.","tags":["ha"],"priority":"high"}`, s.body, "a priority is sent when given")
}

func TestTasksShowSaysATaskStillAsks(t *testing.T) {
	watched := sampleTask
	watched.StillAsk = true
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, watched) })
	var out bytes.Buffer
	require.NoError(t, TasksShowCmd{NodeFlags: s.flags(t), ID: sampleTask.ID}.run(&out))
	assert.Contains(t, out.String(), "still ask:   yes, every call goes to the gate")
}

// TestTheTaskActsOfADR0072SendWhatTheyWereGiven: comment, edit, release and
// accept each reach their route with their body, an edit only the fields set.
func TestTheTaskActsOfADR0072SendWhatTheyWereGiven(t *testing.T) {
	desc, how := "Write it again.", ""
	for name, c := range map[string]struct {
		run        func(NodeFlags, *bytes.Buffer) error
		path, body string
	}{
		"comment": {func(f NodeFlags, w *bytes.Buffer) error {
			return TasksCommentCmd{NodeFlags: f, ID: sampleTask.ID, Comment: "use the staging bucket"}.run(w)
		}, "POST /v1/tasks/" + sampleTask.ID + "/comment", `{"comment":"use the staging bucket"}`},
		"edit": {func(f NodeFlags, w *bytes.Buffer) error {
			return TasksEditCmd{NodeFlags: f, ID: sampleTask.ID, Description: &desc, How: &how}.run(w)
		}, "PATCH /v1/tasks/" + sampleTask.ID, `{"description":"Write it again.","how":""}`},
		"release": {func(f NodeFlags, w *bytes.Buffer) error {
			return TasksReleaseCmd{NodeFlags: f, ID: sampleTask.ID, Reason: "stuck"}.run(w)
		}, "POST /v1/tasks/" + sampleTask.ID + "/release", `{"reason":"stuck"}`},
		"accept": {func(f NodeFlags, w *bytes.Buffer) error {
			return TasksAcceptCmd{NodeFlags: f, ID: sampleTask.ID}.run(w)
		}, "POST /v1/tasks/" + sampleTask.ID + "/accept", ``},
		"reject": {func(f NodeFlags, w *bytes.Buffer) error {
			return TasksRejectCmd{NodeFlags: f, ID: sampleTask.ID, Reason: "not now"}.run(w)
		}, "POST /v1/tasks/" + sampleTask.ID + "/reject", `{"reason":"not now"}`},
		"priority": {func(f NodeFlags, w *bytes.Buffer) error {
			return TasksPriorityCmd{NodeFlags: f, ID: sampleTask.ID, Priority: "high"}.run(w)
		}, "PUT /v1/tasks/" + sampleTask.ID + "/priority", `{"priority":"high"}`},
		"promote": {func(f NodeFlags, w *bytes.Buffer) error {
			return TasksPromoteCmd{NodeFlags: f, ID: sampleTask.ID}.run(w)
		}, "POST /v1/tasks/" + sampleTask.ID + "/promote", ``},
		"edit a draft's tags": {func(f NodeFlags, w *bytes.Buffer) error {
			return TasksEditCmd{NodeFlags: f, ID: sampleTask.ID, Tag: []string{"reports", "team"}}.run(w)
		}, "PATCH /v1/tasks/" + sampleTask.ID, `{"tags":["reports","team"]}`},
	} {
		s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, sampleTask) })
		var out bytes.Buffer
		require.NoError(t, c.run(s.flags(t), &out), name)
		assert.Equal(t, c.path, s.path, name)
		if c.body == "" {
			assert.Empty(t, s.body, name)
		} else {
			assert.JSONEq(t, c.body, s.body, name)
		}
		assert.Equal(t, sampleTask.ID+" open\n", out.String(), name)
	}
}

func TestTasksShowSaysATaskIsUnacceptedAndWhatAnEditReplaced(t *testing.T) {
	edited := sampleTask
	edited.Unaccepted = true
	edited.Log = []task.LogEntry{{At: sampleTask.Created, By: "agent:boss", Kind: task.EntryEdit, Field: task.FieldDescription, Text: "Write it."}}
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, edited) })
	var out bytes.Buffer
	require.NoError(t, TasksShowCmd{NodeFlags: s.flags(t), ID: sampleTask.ID}.run(&out))
	assert.Contains(t, out.String(), "pao tasks accept "+sampleTask.ID)
	assert.Contains(t, out.String(), "pao tasks reject "+sampleTask.ID)
	assert.Contains(t, out.String(), "agent:boss  edited description, which was: Write it.")
}

// TestTasksShowSaysAnUnacceptedTaskIsNotDispatched: a task awaiting
// acceptance is shown as held, with both accept and reject (ADR-0073 point 5).
func TestTasksShowSaysAnUnacceptedTaskIsNotDispatched(t *testing.T) {
	held := sampleTask
	held.Unaccepted, held.AwaitsAcceptance = true, true
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, held) })
	var out bytes.Buffer
	require.NoError(t, TasksShowCmd{NodeFlags: s.flags(t), ID: sampleTask.ID}.run(&out))
	assert.Contains(t, out.String(), "it is not dispatched until you accept it (pao tasks accept "+sampleTask.ID+"), or reject it to cancel it (pao tasks reject "+sampleTask.ID+")")
}

// A draft needs only a description; anything else needs the whole task
// (ADR-0115 point 2).
func TestTasksCreateSendsADraftWithOnlyADescription(t *testing.T) {
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 201, sampleTask) })
	var out bytes.Buffer
	require.NoError(t, TasksCreateCmd{NodeFlags: s.flags(t), Description: "An idea.", Draft: true}.run(&out))
	assert.JSONEq(t, `{"title":"","description":"An idea.","done":"","tags":null,"draft":true}`, s.body)

	err := TasksCreateCmd{NodeFlags: s.flags(t), Description: "An idea."}.run(&out)
	assert.ErrorContains(t, err, "missing --title, --done, --tag")
	err = TasksCreateCmd{Title: "Report", Done: "Posted."}.run(&out)
	assert.EqualError(t, err, "missing --tag. Supply the missing flags or use --draft")
}

func TestTasksShowInterruptedTurn(t *testing.T) {
	job := sampleTask
	job.Status = task.Running
	job.Interrupted = true
	job.ReportTurn = "private-key"
	s := newStubNode(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/tasks" {
			writeJSON(w, 200, []apitypes.TaskJSON{job})
			return
		}
		writeJSON(w, 200, job)
	})
	var out bytes.Buffer
	require.NoError(t, TasksListCmd{NodeFlags: s.flags(t)}.run(&out))
	assert.Contains(t, out.String(), "running (interrupted)")
	out.Reset()
	require.NoError(t, TasksShowCmd{NodeFlags: s.flags(t), ID: job.ID}.run(&out))
	assert.Contains(t, out.String(), "interrupted; check completed work")
	assert.NotContains(t, out.String(), job.ReportTurn)
}

func TestTasksDismissAsksForTheTask(t *testing.T) {
	dismissed := sampleTask
	dismissed.Status, dismissed.Dismissed, dismissed.Folder = task.Failed, true, "archive"
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, dismissed) })
	var out bytes.Buffer
	require.NoError(t, TasksDismissCmd{NodeFlags: s.flags(t), ID: sampleTask.ID}.run(&out))
	assert.Equal(t, "POST /v1/tasks/"+sampleTask.ID+"/dismiss", s.path)
	assert.Equal(t, sampleTask.ID+" failed, dismissed\n", out.String())
}

func TestTasksCreatePreservesParentError(t *testing.T) {
	const msg = "parent t-20991231-000000-000000 is not a task you can see. Choose a visible task ID or omit parent"
	s := newStubNode(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 404, map[string]string{"error": msg}) })
	var out bytes.Buffer
	err := TasksCreateCmd{NodeFlags: s.flags(t), Draft: true, Description: "draft", Parent: "t-20991231-000000-000000"}.run(&out)
	assert.EqualError(t, err, "404: "+msg)
	assert.Empty(t, out.String())
}
