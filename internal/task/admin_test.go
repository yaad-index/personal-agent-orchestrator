package task

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/core"
)

// adminService is a node where the operator is granted tag r, bee is granted r,
// wasp is granted x, which the operator is not, and boss is granted nothing
// and carries taskmaster, a task-admin tag.
func adminService(t *testing.T) (*Service, *fakeGate) {
	t.Helper()
	g := grants{
		"operator":   {tagGrant("operator", "r")},
		"agent:bee":  {tagGrant("agent:bee", "r")},
		"agent:wasp": {tagGrant("agent:wasp", "x")},
	}
	s, fg := service(t, g)
	s.AgentOwner = func(name string) string {
		if name == "wasp" {
			return "person:other"
		}
		return "operator"
	}
	s.Carries = func(agent string) []string {
		if agent == "boss" {
			return []string{"taskmaster"}
		}
		return g.carried(agent)
	}
	s.TaskAdmin = func(tag string) bool { return tag == "taskmaster" }
	return s, fg
}

func ids(es []Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Task.ID)
	}
	return out
}

// TestATaskAdminAgentSeesItsUsersTasks pins ADR-0071 point 2.
func TestATaskAdminAgentSeesItsUsersTasks(t *testing.T) {
	s, fg := adminService(t)
	ctx := context.Background()
	mine, err := s.Create(ctx, access.Operator, newTask("r"))
	require.NoError(t, err)
	bees, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	wasps, err := s.Create(ctx, access.Agent("wasp"), newTask("x"))
	require.NoError(t, err)
	over, err := s.Create(ctx, access.Operator, newTask("r"))
	require.NoError(t, err)
	_, err = s.Cancel(ctx, access.Operator, over.ID, "")
	require.NoError(t, err)

	boss := access.Agent("boss")
	fg.asked = nil
	got, err := s.List(ctx, boss)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{mine.ID, bees.ID, over.ID}, ids(got), "the operator's own, those the operator's grants reach, open or archived")
	require.Len(t, fg.asked, 1, "the list is gated")
	assert.Equal(t, ActionList, fg.asked[0].Tool)

	_, err = s.Get(ctx, boss, bees.ID)
	assert.NoError(t, err)
	_, err = s.Get(ctx, boss, wasps.ID)
	assert.ErrorIs(t, err, ErrNotFound, "a different user owns the task")

	wasp, err := s.List(ctx, access.Agent("wasp"))
	require.NoError(t, err)
	assert.Equal(t, []string{wasps.ID}, ids(wasp), "an agent without the tag sees as before")
}

// TestATaskAdminAgentsViewIsReadAfresh pins ADR-0071 points 2 and 6: the
// operator's grants and the agent's tags are read on each call. The service
// also asks TaskAdmin on each call, but the node builds TaskAdmin from its
// configuration at start, so a change to the tag's mark applies only after a
// node restart (point 6); the last case checks the service honours the answer.
func TestATaskAdminAgentsViewIsReadAfresh(t *testing.T) {
	ctx := context.Background()
	boss := access.Agent("boss")
	for name, change := range map[string]func(*Service){
		"the administrator belongs to another user": func(s *Service) {
			s.AgentOwner = func(name string) string {
				if name == "boss" {
					return "person:other"
				}
				return "operator"
			}
		},
		"the agent no longer carries the tag": func(s *Service) { s.Carries = func(string) []string { return nil } },
		"the tag loses its mark":              func(s *Service) { s.TaskAdmin = func(string) bool { return false } },
	} {
		s, _ := adminService(t)
		bees, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
		require.NoError(t, err)
		got, err := s.List(ctx, boss)
		require.NoError(t, err)
		require.Equal(t, []string{bees.ID}, ids(got), name)

		change(s)
		got, err = s.List(ctx, boss)
		require.NoError(t, err)
		assert.Empty(t, got, name)
		_, err = s.Get(ctx, boss, bees.ID)
		assert.ErrorIs(t, err, ErrNotFound, name)
		_, err = s.Cancel(ctx, boss, bees.ID, "")
		assert.ErrorIs(t, err, ErrNotFound, name)
	}
}

// TestATaskAdminAgentCancelsATaskInItsViewThroughTheGate pins ADR-0071 points
// 3 and 4: the cancel is gated with the task's title and owner, logged under
// the agent's name, and told to the owner and the assignee.
func TestATaskAdminAgentCancelsATaskInItsViewThroughTheGate(t *testing.T) {
	s, fg := adminService(t)
	ctx := context.Background()
	var told, notified []string
	s.Tell = func(_ context.Context, agent, _, text string) error {
		told = append(told, agent+": "+text)
		return nil
	}
	s.Notify = func(_ context.Context, owner string, _ core.Notice, body string) {
		notified = append(notified, owner+": "+body)
	}
	bees, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	bees.Assignee, bees.Status = "bee", Assigned
	require.NoError(t, s.Store.Put(FolderOpen, bees))

	boss := access.Agent("boss")
	fg.asked = nil
	got, err := s.Cancel(ctx, boss, bees.ID, "no longer needed")
	require.NoError(t, err)
	assert.Equal(t, Canceled, got.Status)
	last := got.Log[len(got.Log)-1]
	assert.Equal(t, LogEntry{At: at, By: "agent:boss", Kind: EntryStatus, Status: Canceled, Text: "no longer needed"}, last)

	require.Len(t, fg.asked, 1)
	assert.Equal(t, ActionCancel, fg.asked[0].Tool)
	assert.Equal(t, "boss", fg.asked[0].Agent)
	var input map[string]string
	require.NoError(t, json.Unmarshal(fg.asked[0].Input, &input))
	assert.Equal(t, map[string]string{"id": bees.ID, "title": "Weekly report", "owner": "agent:bee"}, input)

	require.Len(t, told, 1)
	assert.Contains(t, told[0], "bee: Task "+bees.ID)
	assert.Contains(t, told[0], "canceled by agent:boss")
	require.Len(t, notified, 1)
	assert.Contains(t, notified[0], "agent:bee: Task "+bees.ID)
	assert.Contains(t, notified[0], "canceled by agent:boss")

	e, err := s.Get(ctx, access.Operator, bees.ID)
	require.NoError(t, err)
	assert.Equal(t, FolderArchive, e.Folder)

	_, err = s.Cancel(ctx, boss, bees.ID, "")
	assert.ErrorIs(t, err, ErrBadRequest, "a task that is over is not canceled again")
}

func TestATaskAdminAgentsCancelTheGateRefusesChangesNothing(t *testing.T) {
	s, fg := adminService(t)
	ctx := context.Background()
	bees, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	fg.deny = true
	_, err = s.Cancel(ctx, access.Agent("boss"), bees.ID, "")
	require.ErrorIs(t, err, ErrDenied)
	fg.deny = false
	e, err := s.Get(ctx, access.Operator, bees.ID)
	require.NoError(t, err)
	assert.Equal(t, Open, e.Task.Status)
	assert.Equal(t, FolderOpen, e.Folder)
}

// TestOnlyATaskAdminAgentCancelsAnothersTask: an agent that sees a task by its
// own grant still may not cancel it, as before ADR-0071.
func TestOnlyATaskAdminAgentCancelsAnothersTask(t *testing.T) {
	s, _ := adminService(t)
	ctx := context.Background()
	mine, err := s.Create(ctx, access.Operator, newTask("r"))
	require.NoError(t, err)
	_, err = s.Get(ctx, access.Agent("bee"), mine.ID)
	require.NoError(t, err, "bee sees it by its grant on r")
	_, err = s.Cancel(ctx, access.Agent("bee"), mine.ID, "")
	assert.ErrorIs(t, err, ErrDenied)
}

// TestATaskMayNotCarryATaskAdminTag pins ADR-0071 point 5.
func TestATaskMayNotCarryATaskAdminTag(t *testing.T) {
	s, _ := adminService(t)
	_, err := s.Create(context.Background(), access.Operator, newTask("r", "taskmaster"))
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `"taskmaster"`)
	all, err := s.Store.List()
	require.NoError(t, err)
	assert.Empty(t, all)
}

// TestOnlyAnAgentIsATaskAdmin: a subject that is not an agent is never one,
// even under the name of an agent carrying the tag, so it learns nothing of a
// task, not even that it is over.
func TestOnlyAnAgentIsATaskAdmin(t *testing.T) {
	s, _ := adminService(t)
	ctx := context.Background()
	over, err := s.Create(ctx, access.Operator, newTask("r"))
	require.NoError(t, err)
	_, err = s.Cancel(ctx, access.Operator, over.ID, "")
	require.NoError(t, err)
	_, err = s.Cancel(ctx, access.Subject{Name: "boss"}, over.ID, "")
	assert.ErrorIs(t, err, ErrNotFound)
}

// TestATaskMayCarryOnlyTagsTheRegistryDefines pins ADR-0136: creating,
// promoting and dispatching refuse or hold a task by the tag the registry
// does not define, named.
func TestATaskMayCarryOnlyTagsTheRegistryDefines(t *testing.T) {
	s, _ := adminService(t)
	ctx := context.Background()
	defined := map[string]bool{"r": true}
	s.Undefined = func(tags []string) (string, bool) {
		for _, tag := range tags {
			if !defined[tag] {
				return tag, true
			}
		}
		return "", false
	}
	_, err := s.Create(ctx, access.Operator, newTask("rr"))
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `undefined tag "rr" in node configuration`)
	all, err := s.Store.List()
	require.NoError(t, err)
	assert.Empty(t, all)

	// a draft is checked as it is made, and again when promoted
	draft := draftOf(t, s, access.Operator, newTask("r"))
	delete(defined, "r")
	_, err = s.Promote(ctx, access.Operator, draft.ID)
	require.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `undefined tag "r" in node configuration`)
	assert.Equal(t, Draft, get(t, s, draft.ID).Status)
}

func TestADispatchHoldsATaskWhoseTagTheRegistryNoLongerDefines(t *testing.T) {
	fleet := &fakeFleet{candidates: []Candidate{{Profile: "writer", Name: "bee", Tags: []string{"r"}, Account: "sub"}}}
	d, s := dispatcher(t, opGrants("r"), fleet, headroomOf{"sub": true})
	tk := create(t, s, access.Operator, "r")
	s.Undefined = func(tags []string) (string, bool) { return "r", true }
	d.Pass(context.Background())
	got := get(t, s, tk.ID)
	assert.Empty(t, got.Assignee)
	assert.Equal(t, `waiting: undefined tag "r" in node configuration`, got.Log[len(got.Log)-1].Text)
}

func TestUserAndGrantorAccess(t *testing.T) {
	s, _ := adminService(t)
	item := Task{Owner: "person:pat", Grantor: "agent:author", Maker: "agent:boss", Assignee: "wasp", Tags: []string{"r"}}
	for _, who := range []access.Subject{access.Operator, access.Person("pat"), access.Person("other"), access.Agent("author")} {
		assert.True(t, s.readable(who, item), who.String())
		assert.True(t, s.steward(who, item), who.String())
	}
	for _, who := range []access.Subject{access.Agent("boss"), access.Person("stranger")} {
		assert.False(t, s.readable(who, item))
		assert.False(t, s.steward(who, item))
	}
	for _, name := range []string{"bee", "wasp"} {
		assert.True(t, s.readable(access.Agent(name), item))
		assert.False(t, s.steward(access.Agent(name), item))
	}
	item.Owner = "operator"
	assert.True(t, s.steward(access.Agent("boss"), item))
}

func TestPersonAccessFollowsAssignmentEvenAcrossUsers(t *testing.T) {
	s, _ := adminService(t)
	who := access.Person("other")
	s.Auth = access.Matrix{Grants: grants{"person:other": {tagGrant("person:other", "r")}}}
	item := Task{Owner: "person:pat", Grantor: "agent:bee", Tags: []string{"r"}}
	assert.False(t, s.readable(who, item))
	assert.False(t, s.steward(who, item))
	item.Assignee = "wasp"
	assert.True(t, s.readable(who, item))
	assert.True(t, s.steward(who, item))
}
