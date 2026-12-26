package task

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
)

// draftOf is a draft owned by who, with what n gives.
func draftOf(t *testing.T, s *Service, who access.Subject, n New) Task {
	t.Helper()
	n.Draft = true
	tk, err := s.Create(context.Background(), who, n)
	require.NoError(t, err)
	return tk
}

// TestADraftNeedsOnlyADescription pins ADR-0115 point 2: no title, no
// definition of done and no tags are needed while it is a draft, and its
// title is its description's first line.
func TestADraftNeedsOnlyADescription(t *testing.T) {
	s, fg := adminService(t)
	got := draftOf(t, s, access.Agent("bee"), New{Profile: "writer", Description: "Look into the flaky backup.\nIt failed twice last week."})
	assert.Equal(t, Draft, got.Status)
	assert.Equal(t, "Look into the flaky backup.", got.Title)
	assert.Empty(t, got.Tags)
	assert.Empty(t, got.Done)
	require.Len(t, fg.asked, 1, "creating a draft is gated as creating a task is")
	assert.Equal(t, ActionCreate, fg.asked[0].Tool)
	assert.JSONEq(t, `{"profile":"writer","title":"Look into the flaky backup.","tags":"","draft":"true"}`, string(fg.asked[0].Input))

	e, err := s.Get(context.Background(), access.Agent("bee"), got.ID)
	require.NoError(t, err, "a draft is kept as a file that reads back")
	assert.Equal(t, FolderOpen, e.Folder)
	assert.Equal(t, Draft, e.Task.Status)
	assert.Equal(t, got.Description, e.Task.Description)

	_, err = s.Create(context.Background(), access.Agent("bee"), New{Profile: "writer", Draft: true, Description: " "})
	assert.ErrorIs(t, err, ErrBadRequest, "a draft still needs a description")
	_, err = s.Create(context.Background(), access.Agent("bee"), New{Profile: "writer", Description: "Live, without the rest."})
	assert.ErrorIs(t, err, ErrBadRequest, "a live task still needs the whole shape")
}

// TestADraftIsNeverDispatched pins ADR-0115 points 1 and 4: no configured
// agent, no one-off and no budget-exempt priority picks it up, whole or not,
// and it reaches no agent. Promoted, it is dispatched as any open task is.
func TestADraftIsNeverDispatched(t *testing.T) {
	for name, agents := range map[string][]Candidate{
		"an agent carries its tags":   {{Name: "bee", Tags: []string{"r"}, Account: "sub", Running: true}},
		"only a one-off could run it": nil,
	} {
		fleet := &fakeFleet{candidates: agents}
		o := &fakeOneOffs{profiles: []Profile{{Name: "writer", Tags: []string{"r"}, Account: "sub"}, {Name: "any", Account: "sub"}}}
		d, s := oneOffDispatcher(t, opGrants("r"), fleet, headroomOf{}, o)
		ctx := context.Background()
		whole := newTask("r")
		whole.Priority = "high"
		full := draftOf(t, s, access.Operator, whole)
		bare := draftOf(t, s, access.Operator, New{Profile: "writer", Description: "Some idea."})

		for range 3 {
			d.Pass(ctx)
		}
		d.Wait()
		for _, id := range []string{full.ID, bare.ID} {
			got := get(t, s, id)
			assert.Equal(t, Draft, got.Status, name)
			assert.Empty(t, got.Assignee, name)
			assert.Empty(t, got.Log, "%s: not even a waiting note: dispatch never looks at it", name)
		}
		assert.Empty(t, fleet.sent("bee"), name)
		spawned, _ := o.snapshot()
		assert.Empty(t, spawned, "%s: no one-off, though a profile with no tags carries every tag of a tagless draft", name)

		// Promoted, the exempt one goes ahead without headroom, as any open
		// task of that priority does.
		_, err := s.Promote(ctx, access.Operator, full.ID)
		require.NoError(t, err, name)
		passUntil(t, d, func() bool { return get(t, s, full.ID).Assignee != "" })
		d.Wait()
		assert.Equal(t, Draft, get(t, s, bare.ID).Status, name)
	}
}

// TestAPromotionThatIsNotWholeLeavesTheDraft pins ADR-0115 point 3: what
// dispatch requires is checked at promotion as at creation, and a draft that
// fails stays a draft with the reason, before the gate is asked.
func TestAPromotionThatIsNotWholeLeavesTheDraft(t *testing.T) {
	s, fg := adminService(t)
	ctx := context.Background()
	bee := access.Agent("bee")
	noDone := newTask("r")
	noDone.Done = ""
	for name, c := range map[string]struct {
		n    New
		want string
	}{
		"no done":        {noDone, "done, the definition of done"},
		"no tags":        {New{Profile: "writer", Title: "x", Description: "y", Done: "z"}, "at least one tag is required"},
		"a secret's tag": {func() New { n := newTask("r"); n.Attachments.Secret = "report-api"; return n }(), "may be named only by a task carrying one of the tags vault"},
	} {
		s.SecretTags = func(string) []string { return []string{"vault"} }
		tk := draftOf(t, s, bee, c.n)
		fg.asked = nil
		_, err := s.Promote(ctx, bee, tk.ID)
		require.ErrorIs(t, err, ErrBadRequest, name)
		assert.ErrorContains(t, err, "task "+tk.ID+" stays a draft: ", name)
		assert.ErrorContains(t, err, c.want, name)
		assert.Empty(t, fg.asked, name)
		kept, _, err := s.Store.Get(tk.ID)
		require.NoError(t, err, name)
		assert.Equal(t, Draft, kept.Status, name)
	}
}

// TestTheOwnersTagsAreReadAtPromotion pins ADR-0115 point 3 and ADR-0060
// point 3: a tag its owner held when it wrote the draft but holds no longer
// stops the promotion, whoever promotes it.
func TestTheOwnersTagsAreReadAtPromotion(t *testing.T) {
	g := grants{"operator": {tagGrant("operator", "r")}, "agent:bee": {tagGrant("agent:bee", "r")}}
	s, _ := service(t, g)
	ctx := context.Background()
	tk := draftOf(t, s, access.Agent("bee"), newTask("r"))
	delete(g, "agent:bee")
	for _, who := range []access.Subject{access.Agent("bee"), access.Operator} {
		_, err := s.Promote(ctx, who, tk.ID)
		require.ErrorIs(t, err, ErrBadRequest, who.String())
		assert.ErrorContains(t, err, `its owner agent:bee does not hold tag "r"`, who.String())
	}
	assert.Equal(t, Draft, get(t, s, tk.ID).Status)
}

// TestADraftPromotedByItsOwnerIsAskedAsACreateIs pins ADR-0115 point 3 and
// ADR-0061: an agent's own promotion goes to the gate under its own action
// with the whole task, its log records it, and its owner is not told of its
// own act.
func TestADraftPromotedByItsOwnerIsAskedAsACreateIs(t *testing.T) {
	s, fg, h := stewardService(t)
	ctx := context.Background()
	bee := access.Agent("bee")
	tk := draftOf(t, s, bee, newTask("r"))
	fg.asked = nil
	got, err := s.Promote(ctx, bee, tk.ID)
	require.NoError(t, err)
	assert.Equal(t, Open, got.Status)
	assert.False(t, got.Unaccepted)
	assert.Equal(t, LogEntry{At: at, By: "agent:bee", Kind: EntryStatus, Status: Open, Text: "promoted from a draft"}, last(got))
	require.Len(t, fg.asked, 1)
	assert.Equal(t, ActionPromote, fg.asked[0].Tool)
	var in map[string]any
	require.NoError(t, json.Unmarshal(fg.asked[0].Input, &in))
	assert.Equal(t, "Write the weekly report.", in["description"], "the whole task is shown")
	assert.Equal(t, "agent:bee", in["owner"])
	assert.Empty(t, h.owners.all())
	assert.Empty(t, h.delivered, "no assignee yet to tell")

	_, err = s.Promote(ctx, bee, tk.ID)
	assert.ErrorIs(t, err, ErrBadRequest, "it is a draft no longer")

	other := draftOf(t, s, bee, newTask("r"))
	fg.deny = true
	_, err = s.Promote(ctx, bee, other.ID)
	assert.ErrorIs(t, err, ErrDenied)
	assert.Equal(t, Draft, get(t, s, other.ID).Status, "a refused promotion changes nothing")
}

// TestAnAgentPromotesTheOperatorsDraftOnlyUnderItsOwnAction pins ADR-0115
// point 3: the operator's draft, promoted by an agent, is judged as
// pao.promote_operator_task, the level of creating the operator's task, and
// starts unaccepted though the operator answered; the other tool is refused
// before the gate, either way round.
func TestAnAgentPromotesTheOperatorsDraftOnlyUnderItsOwnAction(t *testing.T) {
	s, fg, h := stewardService(t)
	fg.via = "operator"
	ctx := context.Background()
	boss := access.Agent("boss")
	op := draftOf(t, s, access.Operator, newTask("r"))
	bees := draftOf(t, s, access.Agent("bee"), newTask("r"))
	fg.asked = nil

	_, err := s.Promote(ctx, boss, op.ID)
	assert.ErrorIs(t, err, ErrDenied)
	assert.ErrorContains(t, err, "promote_operator_task")
	_, err = s.PromoteForOperator(ctx, boss, bees.ID)
	assert.ErrorIs(t, err, ErrBadRequest)
	_, err = s.PromoteForOperator(ctx, access.Operator, op.ID)
	assert.ErrorIs(t, err, ErrBadRequest, "the operator promotes its own with promote")
	assert.Empty(t, fg.asked, "none reached the gate")

	got, err := s.PromoteForOperator(ctx, boss, op.ID)
	require.NoError(t, err)
	assert.Equal(t, Open, got.Status)
	require.Len(t, fg.asked, 1)
	assert.Equal(t, ActionPromoteForOperator, fg.asked[0].Tool)
	assert.True(t, got.Unaccepted, "promoted by other than its owner: standing authorization off until the operator accepts it")
	assert.Contains(t, last(got).Text, "standing authorization off: agent:boss promoted it")
	require.Len(t, h.owners.all(), 1)
	assert.Equal(t, "operator: Task "+op.ID+" (Weekly report): promoted from a draft by agent:boss, to be dispatched.", h.owners.all()[0])

	// The bee's own draft, promoted by the operator, is the bee's: standing
	// authorization is the operator's tasks' alone (ADR-0062 point 1).
	b, err := s.Promote(ctx, access.Operator, bees.ID)
	require.NoError(t, err)
	assert.False(t, b.Unaccepted)
	assert.Contains(t, h.owners.all()[1], "agent:bee: Task "+bees.ID)
}

// TestTheOperatorsOwnPromotionIsNotAsked: the gate judges what agents do;
// the operator's own draft starts accepted.
func TestTheOperatorsOwnPromotionIsNotAsked(t *testing.T) {
	s, fg := adminService(t)
	tk := draftOf(t, s, access.Operator, newTask("r"))
	got, err := s.Promote(context.Background(), access.Operator, tk.ID)
	require.NoError(t, err)
	assert.False(t, got.Unaccepted)
	assert.Empty(t, fg.asked)
}

// TestAnExemptPriorityIsTheOperatorsToPromote pins ADR-0115 point 3 and
// ADR-0113 point 4: a draft the operator gave an exempt priority is promoted
// by the operator alone, so an agent's promotion is budget-gated.
func TestAnExemptPriorityIsTheOperatorsToPromote(t *testing.T) {
	s, fg := adminService(t)
	ctx := context.Background()
	bee := access.Agent("bee")
	tk := draftOf(t, s, bee, newTask("r"))
	_, err := s.SetPriority(ctx, access.Operator, tk.ID, "high")
	require.NoError(t, err)
	fg.asked = nil
	_, err = s.Promote(ctx, bee, tk.ID)
	assert.ErrorIs(t, err, ErrDenied)
	assert.ErrorContains(t, err, "stays a draft")
	assert.Empty(t, fg.asked)
	_, err = s.Promote(ctx, access.Operator, tk.ID)
	require.NoError(t, err)
}

// TestADraftIsManagedByWhoMayCancelIt pins ADR-0115 point 5: who may cancel,
// edit or promote a task may do it to a draft, and an agent never reaches
// another's draft.
func TestADraftIsManagedByWhoMayCancelIt(t *testing.T) {
	s, _ := adminService(t)
	ctx := context.Background()
	bee, wasp := access.Agent("bee"), access.Agent("wasp")
	hidden := draftOf(t, s, bee, New{Profile: "writer", Description: "Bee's idea."})
	shared := draftOf(t, s, access.Operator, newTask("r"))
	title := "New"

	_, err := s.Get(ctx, wasp, hidden.ID)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = s.EditTask(ctx, wasp, hidden.ID, Edit{Title: &title})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = s.Promote(ctx, wasp, hidden.ID)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = s.Cancel(ctx, wasp, hidden.ID, "")
	assert.ErrorIs(t, err, ErrNotFound)
	all, err := s.List(ctx, wasp)
	require.NoError(t, err)
	assert.NotContains(t, ids(all), hidden.ID)

	_, err = s.Promote(ctx, bee, shared.ID)
	assert.ErrorIs(t, err, ErrDenied, "bee sees the operator's draft by its tag, but may not act on it")
	_, err = s.EditTask(ctx, bee, shared.ID, Edit{Title: &title})
	assert.ErrorIs(t, err, ErrDenied)

	got, err := s.Cancel(ctx, bee, hidden.ID, "not worth it")
	require.NoError(t, err, "deleting a draft is canceling it")
	assert.Equal(t, Canceled, got.Status)
	_, folder, err := s.Store.Get(hidden.ID)
	require.NoError(t, err)
	assert.Equal(t, FolderArchive, folder)
}

// TestOnlyADraftsTagsAreEdited pins ADR-0115 point 2: a draft's tags are
// filled in before promotion, checked against its owner, and logged; a live
// task's tags stay as made (ADR-0072 point 3).
func TestOnlyADraftsTagsAreEdited(t *testing.T) {
	s, _ := adminService(t)
	ctx := context.Background()
	bee := access.Agent("bee")
	tk := draftOf(t, s, bee, New{Profile: "writer", Description: "Bee's idea."})
	done := "It is done."
	got, err := s.EditTask(ctx, bee, tk.ID, Edit{Done: &done, Tags: &[]string{"r"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"r"}, got.Tags)
	assert.Equal(t, LogEntry{At: at, By: "agent:bee", Kind: EntryEdit, Field: FieldTags, Text: ""}, last(got))

	_, err = s.EditTask(ctx, bee, tk.ID, Edit{Tags: &[]string{"x"}})
	assert.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, `its owner agent:bee does not hold tag "x"`)
	_, err = s.EditTask(ctx, bee, tk.ID, Edit{Tags: &[]string{"taskmaster"}})
	assert.ErrorIs(t, err, ErrBadRequest)

	promoted, err := s.Promote(ctx, bee, tk.ID)
	require.NoError(t, err)
	_, err = s.EditTask(ctx, bee, promoted.ID, Edit{Tags: &[]string{"r", "s"}})
	assert.ErrorIs(t, err, ErrBadRequest)
	assert.ErrorContains(t, err, "only a draft's tags are edited")
	empty := ""
	_, err = s.EditTask(ctx, bee, promoted.ID, Edit{Done: &empty})
	assert.ErrorIs(t, err, ErrBadRequest, "a live task's done is required again")
}

// TestAnOperatorsDraftAnAgentMakesGoesThroughCreateForOperator pins ADR-0115
// point 5 with ADR-0073: an agent makes the operator's draft only under the
// action that makes the operator's task.
func TestAnOperatorsDraftAnAgentMakesGoesThroughCreateForOperator(t *testing.T) {
	s, fg := adminService(t)
	got, err := s.CreateForOperator(context.Background(), access.Agent("boss"), New{Profile: "writer", Description: "An idea for you.", Draft: true})
	require.NoError(t, err)
	assert.Equal(t, Draft, got.Status)
	assert.Equal(t, "operator", got.Owner)
	require.Len(t, fg.asked, 1)
	assert.Equal(t, ActionCreateForOperator, fg.asked[0].Tool)
	assert.Contains(t, string(fg.asked[0].Input), `"draft":true`)
}

func TestADraftTitleIsCutOnARuneBoundary(t *testing.T) {
	long := strings.Repeat("é", MaxTitle)
	title := New{Profile: "writer", Draft: true, Description: long}.title()
	assert.LessOrEqual(t, len(title), MaxTitle)
	assert.True(t, strings.HasPrefix(long, title))
	assert.Equal(t, "Given", New{Profile: "writer", Draft: true, Title: "Given", Description: "d"}.title())
	assert.Empty(t, New{Profile: "writer", Description: "d"}.title(), "a live task's title is never made up")
}
