package task

import (
	"github.com/stretchr/testify/require"
	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"os"
	"path/filepath"
	"testing"
)

func testTaskSourceOwnership(t *testing.T, s *Service) {
	ctx := t.Context()
	got, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	require.Equal(t, Authority{"person:pat", "agent:bee", "writer", "pat"}, got.Authority())
	require.Equal(t, "agent:bee", got.Maker)
	require.NoError(t, got.Validate())
	got.Owner = "agent:bee"
	require.Error(t, got.Validate())
	got.Owner = "person:pat"
	got.Grantor = ""
	require.Error(t, got.Validate())
	got.Grantor = "operator"
	require.False(t, s.steward(access.Agent("bee"), got))
	_, err = s.Create(ctx, access.Person("pat"), newTask("r"))
	require.ErrorIs(t, err, ErrDenied)
}

func TestStoreTaskSourceOwnership(t *testing.T) {
	s, _ := service(t, grants{"agent:bee": {tagGrant("agent:bee", "r")}})
	s.Resolve = func(string) (string, string, string) { return "person:pat", "writer", "pat" }
	testTaskSourceOwnership(t, s)
}

func TestOwnershipUpgrade(t *testing.T) {
	for _, state := range []string{"live", "missing", "revoked"} {
		t.Run(state, func(t *testing.T) {
			g := grants{"agent:bee": {tagGrant("agent:bee", "r")}}
			s, _ := service(t, g)
			ctx := t.Context()
			old, err := s.Create(ctx, access.Agent("bee"), newTask("r"))
			require.NoError(t, err)
			if state != "live" {
				delete(g, "agent:bee")
			}
			s.Resolve = func(string) (string, string, string) {
				if state == "missing" {
					return "", "", ""
				}
				return "person:pat", "writer", "pat"
			}
			notices := new(notices)
			s.Notify = notices.notify
			require.NoError(t, s.ReconcileOwnership(ctx, nil))
			require.NoError(t, s.ReconcileOwnership(ctx, nil))
			got, _, err := s.Store.Get(old.ID)
			require.NoError(t, err)
			require.Equal(t, "agent:bee", got.Grantor)
			if state == "missing" {
				require.Equal(t, "operator", got.Owner)
				require.Empty(t, got.GrantorUser)
			} else {
				require.Equal(t, "pat", got.GrantorUser)
			}
			if state == "live" {
				delete(g, "agent:bee")
				_, missing := s.Unauthorized(got)
				require.False(t, missing)
				require.Equal(t, Open, got.Status)
			} else {
				require.Equal(t, Paused, got.Status)
				require.Len(t, notices.all(), 1)
			}
		})
	}
}

func TestReconcilePastUnreadableTask(t *testing.T) {
	s, _ := service(t, grants{"agent:bee": {tagGrant("agent:bee", "r")}})
	s.Resolve = func(string) (string, string, string) { return "person:pat", "writer", "pat" }
	task, err := s.Create(t.Context(), access.Agent("bee"), newTask("r"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(s.Store.Root, FolderOpen, "t-broken.yaml"), []byte("["), 0600))
	require.NoError(t, s.ReconcileOwnership(t.Context(), nil))
	require.Error(t, s.ReconcileOwnership(t.Context(), func(Authority, []string) string { return "r" }))
	got, _, err := s.Store.Get(task.ID)
	require.NoError(t, err)
	require.Equal(t, Paused, got.Status)
}

func TestTaskTagsCheckResolvedOwner(t *testing.T) {
	s, _ := service(t, grants{"agent:bee": {tagGrant("agent:bee", "node")}})
	owner := "pat"
	s.Resolve = func(string) (string, string, string) { return "person:" + owner, "writer", owner }
	s.TagPolicy = access.TagPolicy{AdminOnly: func(tag string) bool { return tag == "node" }, Person: func(name string) (bool, []string) { return name == "admin", nil }}
	require.ErrorContains(t, s.checkCreationTags(access.Person(owner), []string{"ordinary"}), "Add it to the person record")
	_, err := s.Create(t.Context(), access.Agent("bee"), newTask("node"))
	require.ErrorContains(t, err, "requires an admin owner")
	task := Task{Owner: "person:pat", Grantor: "operator", Tags: []string{"node"}}
	tag, blocked := s.Unauthorized(task)
	require.True(t, blocked)
	require.Equal(t, "node", tag)
	owner = "admin"
	created, err := s.Create(t.Context(), access.Agent("bee"), newTask("node"))
	require.NoError(t, err)
	_, blocked = s.Unauthorized(created)
	require.False(t, blocked)
}

// A person reads the tasks they own, and no one else's, which are not found
// to them; they do nothing else to a task here (ADR-0162).
func TestAPersonReadsOnlyTheTasksTheyOwn(t *testing.T) {
	s, fg := service(t, nil)
	ctx := t.Context()
	owned := func(owner string) string {
		created, err := s.Create(ctx, access.Operator, newTask("reports"))
		require.NoError(t, err)
		created.Owner = owner
		require.NoError(t, s.Store.Put(FolderOpen, created))
		return created.ID
	}
	pats, sams := owned("person:pat"), owned("person:sam")

	list, err := s.List(ctx, access.Person("pat"))
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, pats, list[0].Task.ID)
	_, err = s.Get(ctx, access.Person("pat"), pats)
	require.NoError(t, err)
	_, err = s.Get(ctx, access.Person("pat"), sams)
	require.ErrorIs(t, err, ErrNotFound)
	require.Empty(t, fg.asked, "a person's read is not put to the gate")

	_, err = s.Cancel(ctx, access.Person("pat"), pats, "no")
	require.Error(t, err, "a person only reads a task here")
}
