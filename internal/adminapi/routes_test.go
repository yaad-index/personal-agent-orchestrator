package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/metrics"
	"github.com/yaad-index/personal-agent-orchestrator/internal/webauth"
)

type recordingMux struct {
	http.ServeMux
	patterns map[string]bool
}

func (m *recordingMux) Handle(pattern string, h http.Handler) {
	m.patterns[pattern] = true
	m.ServeMux.Handle(pattern, h)
}

func (m *recordingMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(h))
}

// Enable all optional routes. A request reaching a feature before authentication
// fails the test through a nil embedded interface or an unexpected call.
func TestOperatorRoutes(t *testing.T) {
	s, err := New(nil, token)
	require.NoError(t, err)
	s.uploads = func(http.ResponseWriter, *http.Request) { panic("unauthenticated upload") }
	s.decider = struct{ Decider }{}
	s.temp = struct{ TempAPI }{}
	s.streams = struct{ StreamAPI }{}
	s.defaults = struct{ DefaultsAPI }{}
	s.grants = struct{ GrantsAPI }{}
	s.standing = struct{ StandingAPI }{}
	s.watch = struct{ WatchAPI }{}
	s.lifecycle = struct{ LifecycleAPI }{}
	s.reload = struct{ ReloadAPI }{}
	s.configSync = struct{ ConfigSyncAPI }{}
	s.rejected = struct{ RejectedAPI }{}
	s.notices = struct{ NoticesAPI }{}
	s.identity = struct{ IdentityAPI }{}
	s.budget = func() []apitypes.BudgetJSON { panic("unauthenticated call") }
	s.metrics = func() []metrics.Family { panic("unauthenticated call") }
	s.tasks = struct{ TasksAPI }{}
	s.profiles = struct{ ProfilesAPI }{}
	s.node = func() apitypes.NodeJSON { panic("unauthenticated call") }
	s.caveats = func() apitypes.CaveatsJSON { panic("unauthenticated call") }
	s.restart = func() { panic("unauthenticated call") }
	s.updates = struct{ NodeUpdates }{}
	s.restartCheck = func() error { panic("unauthenticated call") }
	s.agentTags = struct{ AgentTagger }{}
	type mountAPI = Mounts
	s.mountsView = struct{ mountAPI }{}
	s.logDir = "."
	s.agentMode = struct{ AgentModer }{}
	s.remembered = struct{ RememberedRules }{}
	s.fences = struct{ FenceRules }{}
	s.triggers = struct{ TriggersAPI }{}
	s.questions = func() []apitypes.QuestionJSON { panic("unauthenticated call") }
	s.prompts = struct{ PromptsAPI }{}
	s.launchProfiles = func() ([]apitypes.LaunchProfileJSON, error) { panic("unauthenticated call") }
	s.launchProfileFailures = func() ([]apitypes.LaunchProfileFailureJSON, error) { panic("unauthenticated call") }
	s.launchProfile = func(name string) (apitypes.LaunchProfileDetailJSON, error) { panic("unauthenticated call") }
	s.tags = func() ([]apitypes.TagJSON, error) { panic("unauthenticated call") }
	s.bundles = func(ctx context.Context) ([]apitypes.BundleJSON, error) { panic("unauthenticated call") }
	s.skills = func(ctx context.Context) (apitypes.SkillsJSON, error) { panic("unauthenticated call") }
	s.backends = func() ([]apitypes.BackendJSON, error) { panic("unauthenticated call") }
	s.channels = []apitypes.ChannelJSON{}
	s.channelConfig = struct{ ChannelConfigAPI }{}
	s.userSessions = webauth.NewSessions(webauth.Config{CookieName: "test", TTL: time.Hour})

	h := &recordingMux{patterns: make(map[string]bool)}
	s.registerRoutes(h)
	for _, route := range operatorRoutes {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			credentials := []string{"", "Bearer wrong"}
			if route.path == "/v1/signal/example" {
				// A supplied bearer goes to the trigger for key verification.
				credentials = []string{""}
			}
			for _, auth := range credentials {
				r := httptest.NewRequest(route.method, route.path, nil)
				r.Header.Set("Authorization", auth)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				delete(h.patterns, r.Pattern)
				require.Equal(t, http.StatusUnauthorized, w.Code, "auth=%q", auth)
			}
		})
	}
	require.Empty(t, h.patterns, "registered routes missing authentication tests")
}

// operatorRoutes is every route of the admin API, each with a path it serves.
var operatorRoutes = []struct{ method, path string }{
	{"POST", "/v1/uploads/"},
	{"HEAD", "/v1/uploads/file"},
	{"PATCH", "/v1/uploads/file"},
	{"DELETE", "/v1/access/grants"},
	{"DELETE", "/v1/bindings"},
	{"DELETE", "/v1/channels/example/default"},
	{"DELETE", "/v1/config/channels/example"},
	{"DELETE", "/v1/harvests/example"},
	{"DELETE", "/v1/identity/bindings"},
	{"DELETE", "/v1/identity/invitations/example"},
	{"DELETE", "/v1/identity/sessions/example"},
	{"DELETE", "/v1/identity/subjects/example/sessions"},
	{"DELETE", "/v1/identity/subjects/example"},
	{"DELETE", "/v1/policy/remembered"},
	{"DELETE", "/v1/temp/example"},
	{"DELETE", "/v1/triggers/example"},
	{"GET", "/metrics"},
	{"GET", "/v1/access/grants"},
	{"GET", "/v1/agents/example/mode"},
	{"GET", "/v1/agents/example/session"},
	{"GET", "/v1/backends"},
	{"GET", "/v1/bindings"},
	{"GET", "/v1/budget"},
	{"GET", "/v1/bundles"},
	{"GET", "/v1/caveats"},
	{"GET", "/v1/channels"},
	{"GET", "/v1/channels/defaults"},
	{"GET", "/v1/config/channels"},
	{"GET", "/v1/config/sync"},
	{"GET", "/v1/harvests"},
	{"GET", "/v1/harvests/example"},
	{"GET", "/v1/harvests/example/file"},
	{"GET", "/v1/identity/bindings"},
	{"GET", "/v1/identity/invitations"},
	{"GET", "/v1/identity/sessions"},
	{"GET", "/v1/identity/subjects"},
	{"GET", "/v1/inbound/rejected"},
	{"GET", "/v1/launch-profile-failures"},
	{"GET", "/v1/launch-profiles"},
	{"GET", "/v1/launch-profiles/example"},
	{"GET", "/v1/launch-profiles/example/harvests"},
	{"GET", "/v1/mounts"},
	{"GET", "/v1/node"},
	{"GET", "/v1/node/update"},
	{"GET", "/v1/notices"},
	{"GET", "/v1/policy/remembered"},
	{"GET", "/v1/policy/rules"},
	{"GET", "/v1/profile-files"},
	{"GET", "/v1/profile-files/example"},
	{"GET", "/v1/prompts"},
	{"GET", "/v1/questions"},
	{"GET", "/v1/skills"},
	{"GET", "/v1/stream"},
	{"GET", "/v1/tags"},
	{"GET", "/v1/tasks"},
	{"GET", "/v1/tasks/example"},
	{"GET", "/v1/temp"},
	{"GET", "/v1/temp/left"},
	{"GET", "/v1/templates"},
	{"GET", "/v1/templates/example"},
	{"GET", "/v1/triggers"},
	{"GET", "/v1/triggers/example"},
	{"GET", "/v1/watch/example"},
	{"PATCH", "/v1/agents/example/tags"},
	{"PATCH", "/v1/identity/subjects/example/tags"},
	{"PATCH", "/v1/tasks/example"},
	{"POST", "/v1/access/grants"},
	{"POST", "/v1/agents/example/example"},
	{"POST", "/v1/bindings"},
	{"POST", "/v1/config/channels/example/claim"},
	{"POST", "/v1/config/sync"},
	{"POST", "/v1/decisions"},
	{"POST", "/v1/identity/bindings"},
	{"POST", "/v1/identity/invitations"},
	{"POST", "/v1/identity/subjects"},
	{"POST", "/v1/messages"},
	{"POST", "/v1/mounts/clean"},
	{"POST", "/v1/node/log"},
	{"POST", "/v1/node/restart"},
	{"POST", "/v1/node/update/check"},
	{"POST", "/v1/node/update/install"},
	{"POST", "/v1/notices/dismiss"},
	{"POST", "/v1/policy/remembered"},
	{"POST", "/v1/prompts/example"},
	{"POST", "/v1/reactions"},
	{"POST", "/v1/reload"},
	// Signal authenticates with its own trigger key.
	{"POST", "/v1/signal/example"},
	{"POST", "/v1/tasks"},
	{"POST", "/v1/tasks/example/accept"},
	{"POST", "/v1/tasks/example/cancel"},
	{"POST", "/v1/tasks/example/comment"},
	{"POST", "/v1/tasks/example/dismiss"},
	{"POST", "/v1/tasks/example/promote"},
	{"POST", "/v1/tasks/example/reject"},
	{"POST", "/v1/tasks/example/release"},
	{"POST", "/v1/tasks/example/resume"},
	{"POST", "/v1/tasks/example/retry"},
	{"POST", "/v1/temp"},
	{"POST", "/v1/temp/example/collect"},
	{"POST", "/v1/triggers/example/accept"},
	{"POST", "/v1/triggers/example/fire"},
	{"POST", "/v1/triggers/example/key"},
	{"POST", "/v1/triggers/example/resume"},
	{"POST", "/v1/triggers/example/unschedule"},
	{"POST", "/v1/view/example"},
	{"PUT", "/v1/agents/example/mode"},
	{"PUT", "/v1/channels/example/default"},
	{"PUT", "/v1/config/channels/example"},
	{"PUT", "/v1/identity/subjects/example/channels/example"},
	{"PUT", "/v1/identity/subjects/example/chat-level"},
	{"PUT", "/v1/identity/subjects/example/operator"},
	{"PUT", "/v1/identity/subjects/example/permission"},
	{"PUT", "/v1/identity/subjects/example/skills"},
	{"PUT", "/v1/stream/example"},
	{"PUT", "/v1/tasks/example/priority"},
	{"PUT", "/v1/triggers/example"},
}
