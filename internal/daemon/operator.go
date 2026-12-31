package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/migrate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/temp"
)

type operation struct {
	method, path string
	tier         config.NodeTier
}

// Static routes only. Never accept a URL, method, or gate action from an agent.
var operations = map[string]operation{
	"delete_channel":      {"DELETE", "config/channels/{name}", config.NodeRoot},
	"put_channel":         {"PUT", "config/channels/{name}", config.NodeRoot},
	"add_subject":         {"POST", "identity/subjects", config.NodeRoot},
	"set_permission_ask":  {"PUT", "identity/subjects/{name}/channels/permission-ask", config.NodeRoot},
	"set_notification":    {"PUT", "identity/subjects/{name}/channels/notification", config.NodeRoot},
	"choose":              {"POST", "prompts/{name}", config.NodeRoot},
	"decide":              {"POST", "decisions", config.NodeRoot},
	"node":                {"GET", "node", config.NodeAdmin},
	"updates":             {"GET", "node/update", config.NodeAdmin},
	"check_update":        {"POST", "node/update/check", config.NodeAdmin},
	"config_status":       {"GET", "config/sync", config.NodeAdmin},
	"config_sync":         {"POST", "config/sync", config.NodeRoot},
	"reload":              {"POST", "reload", config.NodeRoot},
	"config_check":        {"GET", "-", config.NodeAdmin},
	"config_rollback":     {"POST", "-", config.NodeRoot},
	"upgrade":             {"POST", "-", config.NodeRoot},
	"migrate_profiles":    {"POST", "-", config.NodeRoot},
	"migrate_workflows":   {"POST", "-", config.NodeRoot},
	"agents":              {"GET", "temp", config.NodeAdmin},
	"left":                {"GET", "temp/left", config.NodeAdmin},
	"spawn":               {"POST", "temp", config.NodeAdmin},
	"kill":                {"DELETE", "temp/{name}", config.NodeAdmin},
	"collect":             {"POST", "temp/{name}/collect", config.NodeAdmin},
	"start":               {"POST", "agents/{name}/start", config.NodeAdmin},
	"stop":                {"POST", "agents/{name}/stop", config.NodeAdmin},
	"resume":              {"POST", "agents/{name}/resume", config.NodeAdmin},
	"restart":             {"POST", "agents/{name}/restart", config.NodeAdmin},
	"session":             {"GET", "agents/{name}/session", config.NodeAdmin},
	"mode":                {"GET", "agents/{name}/mode", config.NodeAdmin},
	"set_mode":            {"PUT", "agents/{name}/mode", config.NodeRoot},
	"retag":               {"PATCH", "agents/{name}/tags", config.NodeRoot},
	"message":             {"POST", "-", config.NodeAdmin},
	"watch":               {"GET", "watch/{name}", config.NodeAdmin},
	"stream":              {"GET", "stream", config.NodeAdmin},
	"set_stream":          {"PUT", "stream/{name}", config.NodeRoot},
	"view":                {"POST", "view/{name}", config.NodeAdmin},
	"tasks":               {"GET", "tasks", config.NodeAdmin},
	"task":                {"GET", "tasks/{name}", config.NodeAdmin},
	"create_task":         {"POST", "tasks", config.NodeAdmin},
	"edit_task":           {"PATCH", "tasks/{name}", config.NodeAdmin},
	"priority":            {"PUT", "tasks/{name}/priority", config.NodeAdmin},
	"people":              {"GET", "identity/subjects", config.NodeAdmin},
	"delete_person":       {"DELETE", "identity/subjects/{name}", config.NodeRoot},
	"chat_level":          {"PUT", "identity/subjects/{name}/chat-level", config.NodeAdmin},
	"person_skills":       {"PUT", "identity/subjects/{name}/skills", config.NodeRoot},
	"person_tags":         {"PATCH", "identity/subjects/{name}/tags", config.NodeRoot},
	"operator":            {"PUT", "identity/subjects/{name}/operator", config.NodeRoot},
	"permission":          {"PUT", "identity/subjects/{name}/permission", config.NodeRoot},
	"handles":             {"GET", "identity/bindings", config.NodeAdmin},
	"bind":                {"POST", "identity/bindings", config.NodeRoot},
	"unbind":              {"DELETE", "identity/bindings", config.NodeRoot},
	"invitations":         {"GET", "identity/invitations", config.NodeAdmin},
	"revoke_invitation":   {"DELETE", "identity/invitations/{name}", config.NodeRoot},
	"grants":              {"GET", "access/grants", config.NodeAdmin},
	"grant":               {"POST", "access/grants", config.NodeRoot},
	"revoke_grant":        {"DELETE", "access/grants", config.NodeRoot},
	"channels":            {"GET", "channels", config.NodeAdmin},
	"channel_config":      {"GET", "config/channels", config.NodeAdmin},
	"defaults":            {"GET", "channels/defaults", config.NodeAdmin},
	"set_default":         {"PUT", "channels/{name}/default", config.NodeRoot},
	"clear_default":       {"DELETE", "channels/{name}/default", config.NodeRoot},
	"bindings":            {"GET", "bindings", config.NodeAdmin},
	"add_binding":         {"POST", "bindings", config.NodeRoot},
	"remove_binding":      {"DELETE", "bindings", config.NodeRoot},
	"profiles":            {"GET", "profile-files", config.NodeAdmin},
	"profile":             {"GET", "profile-files/{name}", config.NodeAdmin},
	"launch_profiles":     {"GET", "launch-profiles", config.NodeAdmin},
	"launch_profile":      {"GET", "launch-profiles/{name}", config.NodeAdmin},
	"launch_failures":     {"GET", "launch-profile-failures", config.NodeAdmin},
	"harvests":            {"GET", "harvests", config.NodeAdmin},
	"lineage":             {"GET", "launch-profiles/{name}/harvests", config.NodeAdmin},
	"harvest":             {"GET", "harvests/{name}", config.NodeAdmin},
	"harvest_file":        {"GET", "harvests/{name}/file", config.NodeAdmin},
	"delete_harvest":      {"DELETE", "harvests/{name}", config.NodeAdmin},
	"rejected":            {"GET", "inbound/rejected", config.NodeAdmin},
	"budget":              {"GET", "budget", config.NodeAdmin},
	"skills":              {"GET", "skills", config.NodeAdmin},
	"bundles":             {"GET", "bundles", config.NodeAdmin},
	"tags":                {"GET", "tags", config.NodeAdmin},
	"backends":            {"GET", "backends", config.NodeAdmin},
	"caveats":             {"GET", "caveats", config.NodeAdmin},
	"questions":           {"GET", "questions", config.NodeAdmin},
	"prompts":             {"GET", "prompts", config.NodeAdmin},
	"rules":               {"GET", "policy/rules", config.NodeAdmin},
	"remembered":          {"GET", "policy/remembered", config.NodeAdmin},
	"forget":              {"DELETE", "policy/remembered", config.NodeRoot},
	"remember":            {"POST", "policy/remembered", config.NodeRoot},
	"notices":             {"GET", "notices", config.NodeAdmin},
	"dismiss_notice":      {"POST", "notices/dismiss", config.NodeAdmin},
	"diagnose_hook":       {"GET", "-", config.NodeAdmin},
	"diagnose_egress":     {"GET", "-", config.NodeAdmin},
	"diagnose_statusline": {"GET", "-", config.NodeAdmin},
	"cancel_task":         {"POST", "tasks/{name}/cancel", config.NodeAdmin},
	"resume_task":         {"POST", "tasks/{name}/resume", config.NodeAdmin},
	"retry_task":          {"POST", "tasks/{name}/retry", config.NodeAdmin},
	"dismiss_task":        {"POST", "tasks/{name}/dismiss", config.NodeAdmin},
	"comment_task":        {"POST", "tasks/{name}/comment", config.NodeAdmin},
	"release_task":        {"POST", "tasks/{name}/release", config.NodeAdmin},
	"accept_task":         {"POST", "tasks/{name}/accept", config.NodeAdmin},
	"reject_task":         {"POST", "tasks/{name}/reject", config.NodeAdmin},
	"promote_task":        {"POST", "tasks/{name}/promote", config.NodeAdmin},
}

type operatorEnvironment struct {
	ops    *mcpOps
	tasks  *task.Service
	target func(context.Context, string) (task.Task, error)
}

// Include the implicit profile tag and the current target. Resolve them again
// after approval so a concurrent promotion cannot inherit a lower-tier answer.
func (env operatorEnvironment) scope(ctx context.Context, s *nodeadmin.Service, in nodeadmin.OperatorInput, body []byte) ([]string, error) {
	var tags []string
	switch in.Operation {
	case "start", "stop", "resume", "restart", "kill", "collect":
		tags = s.Carries(in.Name)
	case "spawn", "create_task", "edit_task":
		var req struct {
			Tags    []string
			Profile string
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, nodeadmin.ErrInvalid
		}
		tags = req.Tags
		if req.Profile != "" {
			tags = append(tags, req.Profile)
		}
		if in.Operation != "spawn" && env.tasks != nil {
			if _, admin := env.tasks.AdminTag(tags); admin {
				return nil, nodeadmin.ErrForbidden
			}
		}
	}
	if (strings.HasSuffix(in.Operation, "_task") && in.Operation != "create_task" || in.Operation == "priority") && env.target != nil {
		t, err := env.target(ctx, in.Name)
		if err != nil {
			return nil, nodeadmin.ErrForbidden
		}
		tags = append(tags, t.Tags...)
		if t.Profile != "" {
			tags = append(tags, t.Profile)
		}
	}
	return slices.Clone(tags), nil
}

func installOperations(s *nodeadmin.Service, h http.Handler, token, path string, env operatorEnvironment) {
	var names []string
	for k, op := range operations {
		names = append(names, fmt.Sprintf("%s (%s %s %s)", k, op.tier.String(), op.method, op.path))
	}
	slices.Sort(names)
	s.Operations = strings.Join(names, ", ")
	s.Operator = func(ctx context.Context, who access.Subject, in nodeadmin.OperatorInput) (result any, err error) {
		op, ok := operations[in.Operation]
		if !ok {
			return nil, nodeadmin.ErrInvalid
		}
		body, err := json.Marshal(in.Body)
		if err != nil {
			return nil, err
		}
		if in.Body == nil {
			body = []byte("{}")
		}
		if s.Tier(who) < config.NodeAdmin {
			return nil, nodeadmin.ErrForbidden
		}
		tags, err := env.scope(ctx, s, in, body)
		if err != nil {
			return nil, err
		}
		if len(tags) > 0 && s.TierOf(tags) != config.NodeNone {
			op.tier = config.NodeRoot
		}
		if in.Operation == "spawn" {
			var sr apitypes.SpawnRequestJSON
			if err := json.Unmarshal(body, &sr); err != nil {
				return nil, err
			}
			if sr.User != "" || sr.Mode != "" || sr.TakeOver || sr.Checkout != "" {
				op.tier = config.NodeRoot
			}
		}
		detail := map[string]any{"name": in.Name, "query": in.Query, "body": string(body), "affected_tags": tags}
		out, err := s.ActAt(ctx, who, "operate_"+in.Operation, detail, op.method == "GET", op.tier)
		if err != nil {
			return nil, err
		}
		defer func() { s.Finish(ctx, who, out, err) }()
		switch in.Operation {
		case "accept_task", "decide", "choose":
			if !out.Answered {
				return nil, fmt.Errorf("%w: requires an operator answer", nodeadmin.ErrDenied)
			}
		}
		current, err := env.scope(ctx, s, in, body)
		if err != nil || !slices.Equal(tags, current) || (len(current) > 0 && op.tier != config.NodeRoot && s.TierOf(current) != config.NodeNone) {
			return nil, nodeadmin.ErrForbidden
		}
		if in.Operation == "spawn" && op.tier != config.NodeRoot {
			var sr apitypes.SpawnRequestJSON
			if err := json.Unmarshal(body, &sr); err != nil {
				return nil, err
			}
			if env.ops == nil {
				return nil, nodeadmin.ErrForbidden
			}
			p, err := env.ops.mgr.Spawn(ctx, temp.SpawnRequest{Profile: sr.Profile, Name: sr.Name, Channel: sr.Channel, Tags: sr.Tags, Seed: sr.Seed, Requester: who})
			return apitypes.SpawnJSON{Name: p.Name}, err
		}
		if in.Operation == "config_sync" && in.Query["branch"] != "" {
			return ConfigFolder(path).Sync(ctx, "", in.Query["branch"])
		}
		if op.path != "-" {
			return op.invoke(ctx, h, token, in, string(body))
		}
		switch in.Operation {
		case "message":
			text, _ := in.Body["text"].(string)
			if in.Name == "" || strings.TrimSpace(text) == "" {
				return nil, nodeadmin.ErrInvalid
			}
			return env.ops.Send(ctx, who, false, in.Name, text, func() error { return nil })
		case "config_check":
			cfg, notes, err := CheckConfig(path)
			if err != nil {
				return nil, errors.New("configuration check failed, inspect the configuration locally")
			}
			return map[string]any{"node": cfg.Orchestrator.Node, "notes": notes}, nil
		case "config_rollback":
			return ConfigFolder(path).Rollback(ctx, in.Name)
		case "upgrade":
			return config.UpgradeFile(path)
		case "migrate_profiles", "migrate_workflows":
			var opts struct {
				Names, Assign map[string]string
				Apply         bool
			}
			if err := json.Unmarshal(body, &opts); err != nil {
				return nil, err
			}
			if in.Operation == "migrate_profiles" {
				return migrate.Run(migrate.Options{Config: path, Names: opts.Names, Assign: opts.Assign, Apply: opts.Apply})
			}
			return migrate.Workflows(migrate.WorkflowOptions{Config: path, Names: opts.Names, Apply: opts.Apply})
		case "diagnose_hook", "diagnose_egress", "diagnose_statusline":
			// Pair helper diagnostics with the state their reports feed.
			view := map[string]string{"diagnose_hook": "node", "diagnose_egress": "caveats", "diagnose_statusline": "budget"}[in.Operation]
			state, err := operations[view].invoke(ctx, h, token, nodeadmin.OperatorInput{Operation: view}, "{}")
			if err != nil {
				return nil, err
			}
			events, err := nodelog.Read(s.LogDir, nodelog.Filter{Text: strings.TrimPrefix(in.Operation, "diagnose_")})
			return map[string]any{view: state, "events": events}, err
		}
		return nil, nodeadmin.ErrInvalid
	}
}

// Dispatch in process. There is no network transport or redirect handling.
func (op operation) invoke(ctx context.Context, h http.Handler, token string, in nodeadmin.OperatorInput, body string) (any, error) {
	if strings.Contains(op.path, "{name}") && (in.Name == "" || in.Name == "." || in.Name == ".." || strings.ContainsAny(in.Name, "/\\\x00")) {
		return nil, nodeadmin.ErrInvalid
	}
	path := "/v1/" + strings.ReplaceAll(op.path, "{name}", url.PathEscape(in.Name))
	q := url.Values{}
	for k, v := range in.Query {
		q.Set(k, v)
	}
	if in.Operation == "watch" && q.Get("level") == "" {
		q.Set("level", "1")
	}
	if in.Operation == "stream" || in.Operation == "watch" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, op.method, path+"?"+q.Encode(), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code < 200 || w.Code >= 300 {
		var reply struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(w.Body.Bytes(), &reply) == nil && reply.Error != "" {
			return nil, fmt.Errorf("%s refused (status %d): %s", in.Operation, w.Code, reply.Error)
		}
		return nil, fmt.Errorf("%s refused (status %d)", in.Operation, w.Code)
	}
	switch in.Operation {
	case "watch", "stream":
		return w.Body.String(), nil
	case "harvest_file":
		return w.Body.Bytes(), nil
	}
	if w.Body.Len() == 0 {
		return "done", nil
	}
	return json.RawMessage(w.Body.Bytes()), nil
}
