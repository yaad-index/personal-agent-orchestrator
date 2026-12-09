package mcpsrv

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/task"
	"github.com/yaad-index/personal-agent-orchestrator/internal/upstream"
)

// AgentInfo is one agent as a tool reports it.
type AgentInfo struct {
	Name    string   `json:"name" jsonschema:"the agent's name"`
	Tags    []string `json:"tags" jsonschema:"the tags the agent carries"`
	Backend string   `json:"backend" jsonschema:"the coding-agent harness that runs it"`
	Node    string   `json:"node,omitempty" jsonschema:"the node that hosts it, when it is not this one"`
	State   string   `json:"state" jsonschema:"running or stopped"`
	// Temporary agents also say where they came from and how they are doing.
	Temporary bool   `json:"temporary" jsonschema:"whether it is a temporary agent"`
	Recipe    string `json:"recipe,omitempty" jsonschema:"the recipe a temporary agent was spawned from"`
	Channel   string `json:"channel,omitempty" jsonschema:"the channel a temporary agent's stream is bound to"`
	Flag      string `json:"flag,omitempty" jsonschema:"a temporary agent's status: active, idle or unused"`
}

// RecipeInfo is one recipe as a tool reports it.
type RecipeInfo struct {
	Name        string   `json:"name" jsonschema:"the recipe's name"`
	Description string   `json:"description" jsonschema:"what the recipe is for"`
	Tags        []string `json:"tags,omitempty" jsonschema:"the tags an agent spawned from it carries"`
}

// ChannelInfo is one channel as the governor is told of it. Every field is named
// here, so nothing of a channel's configuration reaches it unless this lists it:
// never a credential, the variable that holds one, an adapter option or an
// endpoint.
type ChannelInfo struct {
	Name   string      `json:"name" jsonschema:"the channel's name"`
	Kind   string      `json:"kind" jsonschema:"what kind of channel it is"`
	Groups []GroupInfo `json:"groups,omitempty" jsonschema:"the group conversations it serves"`
}

// GroupInfo is one admitted group, by name and member policy.
type GroupInfo struct {
	Name    string `json:"name" jsonschema:"the group's name, as a destination names it: group:<name>"`
	Members string `json:"members" jsonschema:"who may act in it"`
}

// KillInfo is what a kill reports.
type KillInfo struct {
	HarvestID   string `json:"harvest_id" jsonschema:"the harvest the agent's outputs were written to"`
	Complete    bool   `json:"complete" jsonschema:"false if a limit stopped the copy"`
	WorkdirKept bool   `json:"workdir_kept" jsonschema:"true if the agent's files were not destroyed because the harvest was incomplete"`
	Files       int    `json:"files" jsonschema:"how many files were harvested"`
	Bytes       int64  `json:"bytes" jsonschema:"how many bytes were harvested"`
	Summary     string `json:"summary" jsonschema:"a readable report of what was harvested"`
}

// FileInfo is one harvested file.
type FileInfo struct {
	Path string `json:"path" jsonschema:"path inside the harvest"`
	Size int64  `json:"size" jsonschema:"size in bytes"`
}

// HarvestInfo describes one harvest.
type HarvestInfo struct {
	ID        string     `json:"id" jsonschema:"the harvest's id"`
	Agent     string     `json:"agent" jsonschema:"the agent whose outputs it holds"`
	Tags      []string   `json:"tags" jsonschema:"the agent's tags when it was killed"`
	Requester string     `json:"requester" jsonschema:"who asked for the kill"`
	Time      string     `json:"time" jsonschema:"when it was harvested, RFC 3339"`
	Complete  bool       `json:"complete" jsonschema:"false if a limit stopped the copy"`
	Bytes     int64      `json:"bytes" jsonschema:"total size of the harvested files"`
	Files     []FileInfo `json:"files,omitempty" jsonschema:"the harvested files; only when one harvest is read"`
}

// The names the gate judges pao's actions by, one per tool. Spawning and killing
// are judged where the temporary-agent manager acts, by these same names.
const (
	ActionList         = "pao.list"
	ActionListRecipes  = "pao.list_recipes"
	ActionListHarvests = "pao.list_harvests"
	ActionReadHarvest  = "pao.read_harvest"
	ActionRoute        = "pao.route"
	ActionSpawn        = "pao.spawn"
	ActionKill         = "pao.kill"
	ActionPropose      = "pao.propose"
	ActionListChannels = "pao.list_channels"
)

// ToolPropose is the tool a governor proposes a command with (ADR-0030). Unlike
// pao's other tools it is offered only to a subject granted it by name, as a tool
// (access.ToolResource): no upstream tool can share the name, since every
// upstream tool's pao-side name holds "__".
const ToolPropose = "propose_command"

// ToolListChannels is the governor's tool for the node's channels. It is offered
// to the governor alone.
const ToolListChannels = "list_channels"

// DefaultServerName is the name a backend gives pao's MCP server: the backend
// adapter configures it under this name, and the gate's rules for pao's tools
// are written against it.
const DefaultServerName = "pao"

// ToolNames are the names of pao's own tools.
var ToolNames = []string{"list_agents", "list_recipes", "send_message", "spawn_agent", "kill_agent", "list_harvests", "read_harvest"}

// ProxiedAction is the name the gate judges pao's call of a proxied tool by:
// "pao." and the tool's pao-side name. A backend's own tool names never begin
// with "pao.", so no rule for one can match pao's call, nor the other way round.
func ProxiedAction(name string) string { return "pao." + name }

// GateRules are the builtin gate rules pao's MCP surface brings: what each of
// pao's actions is read as (reading is low risk; the rest is unclassified, so
// asked unless a stored rule says otherwise), and, at the calling agent's own
// hook, an allow for a call of one of pao's tools, under the name the backend
// gives the tool (mcp__<server>__<tool>). That call is not the agent acting: pao
// is, and pao's action is judged here. A backend that names the server
// otherwise is not matched, so its hook asks too: twice, never not at all.
//
// proxied are the upstream tools pao offers. Each brings the same allow at the
// hook, and pao's call of it is read at the risk the configuration gives it; a
// tool with no risk is unclassified, so asked.
func GateRules(server string, proxied ...upstream.Tool) []gate.Rule {
	rules := []gate.Rule{
		{Tool: ActionList, Risk: gate.RiskRead},
		{Tool: ActionListRecipes, Risk: gate.RiskRead},
		{Tool: ActionListHarvests, Risk: gate.RiskRead},
		{Tool: ActionReadHarvest, Risk: gate.RiskRead},
		{Tool: ActionListChannels, Risk: gate.RiskRead},
		{Tool: task.ActionList, Risk: gate.RiskRead},
		{Tool: task.ActionRead, Risk: gate.RiskRead},
	}
	for _, t := range proxied {
		if t.Risk != "" {
			rules = append(rules, gate.Rule{Tool: ProxiedAction(t.Name), Risk: t.Risk})
		}
	}
	names := append([]string{}, ToolNames...)
	for _, t := range proxied {
		names = append(names, t.Name)
	}
	names = append(names, ToolPropose, ToolListChannels)
	names = append(names, TaskTools...)
	names = append(names, TriggerTools...)
	names = append(names, FileTools...)
	for _, t := range names {
		rules = append(rules, gate.Rule{Tool: "mcp__" + server + "__" + t, Effect: gate.EffectAllow})
	}
	// A proposal only puts a command in front of the operator, who runs it or
	// not; asking first would put a second question to the same person.
	rules = append(rules, gate.Rule{Tool: ActionPropose, Effect: gate.EffectAllow})
	// A report changes only the record of the task the agent was given, and
	// only that agent may make one; asking each time would ask about every
	// step of the work.
	rules = append(rules, gate.Rule{Tool: task.ActionReport, Effect: gate.EffectAllow})
	return rules
}

// Operations is what the tools call. It is the node's existing operations, seen
// from the MCP surface; the daemon supplies it. Operations that act on behalf
// of a caller take its subject, and the operation decides what that subject may
// do, exactly as for the other surfaces: this package never decides for them.
type Operations interface {
	// Agents lists every registered agent, configured and temporary.
	Agents() []AgentInfo
	// Recipes lists the installed recipes.
	Recipes() ([]RecipeInfo, error)
	// Spawn creates a temporary agent and returns its name. When the agent was
	// created but did not become ready it returns the name with the error. A
	// seed, a harvest's id or "latest", makes its workdir from that harvest of
	// the recipe's lineage; empty starts it fresh (ADR-0089).
	Spawn(ctx context.Context, who access.Subject, recipe, name, channel string, tags []string, seed string) (string, error)
	// Kill tears a temporary agent down, harvesting first.
	Kill(ctx context.Context, who access.Subject, name string) (KillInfo, error)
	// Harvests lists the harvests who may read.
	Harvests(who access.Subject) ([]HarvestInfo, error)
	// Harvest returns one harvest, with its files, if who may read it.
	Harvest(who access.Subject, id string) (HarvestInfo, error)
	// HarvestFile returns one harvested file if who may read the harvest.
	HarvestFile(who access.Subject, id, path string) ([]byte, error)
	// Send delivers a message to the agent named, or to every agent carrying
	// the tag, that who may address. The sender the recipients read is who, not
	// anything the caller supplies. approve is called once the recipients who
	// may be addressed are known and before anything is delivered; an error
	// from it delivers nothing.
	Send(ctx context.Context, who access.Subject, byTag bool, target, text string, approve func() error) ([]Delivered, error)
	// Propose shows command, proposed by the agent who, to the subject who
	// started the agent's current turn, for that subject to run or not
	// (ADR-0030 point 3).
	Propose(ctx context.Context, who access.Subject, command string) error
}

// Delivered is the outcome for one addressed agent.
type Delivered struct {
	Agent    string `json:"agent" jsonschema:"the agent addressed"`
	Launched bool   `json:"launched" jsonschema:"whether it had to be started to receive the message"`
	Error    string `json:"error,omitempty" jsonschema:"why delivery to it failed, if it did"`
}

// maxFileBytes bounds what one read_harvest call returns.
const maxFileBytes = 1 << 20

type noInput struct{}

type listAgentsOutput struct {
	Agents []AgentInfo `json:"agents"`
}

type listRecipesOutput struct {
	Recipes []RecipeInfo `json:"recipes"`
}

func (s *Server) addTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_agents",
		Description: "List the agents pao runs: configured and temporary, with name, tags, state and, for a temporary agent, its recipe, channel and status flag. Only agents you may see are listed.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.listAgents)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_recipes",
		Description: "List the recipes a temporary agent can be spawned from.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.listRecipes)

	notDestructive := false
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "send_message",
		Description: "Send a message to an agent by name, or to every agent carrying a tag. The recipients read it as `[you]: text` with your own name; you cannot choose another. You can only address agents you are allowed to; one you may not address is reported as not found.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.sendMessage)

	destructive := true
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "spawn_agent",
		Description: "Start a temporary agent from a recipe, in a fresh isolated working directory or one continuing a harvest of the recipe's, with its stream bound to a channel. It carries the recipe's tags and any extra tags given, each of which must be one your own access reaches. Returns its name. Spawning is gated: you may be asked to wait for the operator.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, s.spawnAgent)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "kill_agent",
		Description: "Tear a temporary agent down. Its outputs are harvested first and the harvest id is returned; nothing the agent made is lost. Killing is gated: you may be asked to wait for the operator.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &destructive},
	}, s.killAgent)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_harvests",
		Description: "List the harvests of killed temporary agents that you may read, newest first.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.listHarvests)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "read_harvest",
		Description: "Read a harvest. With only an id it lists the harvest's files; with a path it returns that file's content (text as is, anything else base64).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, s.readHarvest)
}

// ownTools are the names of pao's own tools, as addTools adds them.
var ownTools = []string{"list_agents", "list_recipes", "send_message", "spawn_agent", "kill_agent", "list_harvests", "read_harvest"}

// notGovernorTools are pao's own tools the governor is not offered.
func (s *Server) notGovernorTools() []string {
	var out []string
	for _, n := range ownTools {
		if !governorTools[n] {
			out = append(out, n)
		}
	}
	return out
}

type spawnInput struct {
	Recipe  string   `json:"recipe" jsonschema:"the recipe to spawn from (see list_recipes)"`
	Name    string   `json:"name,omitempty" jsonschema:"a name for the agent; generated from the recipe if left out"`
	Channel string   `json:"channel,omitempty" jsonschema:"the channel its stream is bound to; the node's only channel if left out"`
	Tags    []string `json:"tags,omitempty" jsonschema:"tags for the agent besides its recipe's; each must be a tag your own access reaches"`
	Seed    string   `json:"seed,omitempty" jsonschema:"a harvest of the recipe's to continue (see list_harvests), or latest for its newest one you may read: the agent's working directory is that harvest, in place of the recipe's source; a fresh one if left out"`
}

type spawnOutput struct {
	Name string `json:"name" jsonschema:"the new agent's name"`
}

func (s *Server) spawnAgent(ctx context.Context, req *mcp.CallToolRequest, in spawnInput) (*mcp.CallToolResult, spawnOutput, error) {
	if in.Recipe == "" {
		return nil, spawnOutput{}, errors.New("a recipe is required")
	}
	name, err := s.ops.Spawn(ctx, subject(req), in.Recipe, in.Name, in.Channel, in.Tags, in.Seed)
	if err != nil {
		return nil, spawnOutput{}, withName(name, err)
	}
	return nil, spawnOutput{Name: name}, nil
}

// withName keeps the name of an agent that was created but is not ready in the
// error the caller sees, since it is how the agent is found afterwards.
func withName(name string, err error) error {
	if name == "" {
		return err
	}
	return fmt.Errorf("agent %q: %w", name, err)
}

type killInput struct {
	Name string `json:"name" jsonschema:"the temporary agent to kill"`
}

func (s *Server) killAgent(ctx context.Context, req *mcp.CallToolRequest, in killInput) (*mcp.CallToolResult, KillInfo, error) {
	if in.Name == "" {
		return nil, KillInfo{}, errors.New("a name is required")
	}
	res, err := s.ops.Kill(ctx, subject(req), in.Name)
	return nil, res, err
}

type listHarvestsOutput struct {
	Harvests []HarvestInfo `json:"harvests"`
}

func (s *Server) listHarvests(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, listHarvestsOutput, error) {
	who := subject(req)
	hs, err := s.ops.Harvests(who)
	if hs == nil {
		hs = []HarvestInfo{}
	}
	if err != nil {
		return nil, listHarvestsOutput{Harvests: hs}, err
	}
	if err := s.approve(ctx, who, ActionListHarvests, nil); err != nil {
		return nil, listHarvestsOutput{Harvests: []HarvestInfo{}}, err
	}
	return nil, listHarvestsOutput{Harvests: hs}, nil
}

type readHarvestInput struct {
	ID   string `json:"id" jsonschema:"the harvest id (see list_harvests)"`
	Path string `json:"path,omitempty" jsonschema:"a file path inside the harvest; leave out to list the files"`
}

type readHarvestOutput struct {
	Harvest  *HarvestInfo `json:"harvest,omitempty" jsonschema:"the harvest and its files, when no path was given"`
	Path     string       `json:"path,omitempty" jsonschema:"the file read"`
	Encoding string       `json:"encoding,omitempty" jsonschema:"utf8 or base64"`
	Content  string       `json:"content,omitempty" jsonschema:"the file's content"`
}

func (s *Server) readHarvest(ctx context.Context, req *mcp.CallToolRequest, in readHarvestInput) (*mcp.CallToolResult, readHarvestOutput, error) {
	who := subject(req)
	if in.ID == "" {
		return nil, readHarvestOutput{}, errors.New("an id is required")
	}
	if in.Path == "" {
		h, err := s.ops.Harvest(who, in.ID)
		if err != nil {
			return nil, readHarvestOutput{}, err
		}
		if err := s.approve(ctx, who, ActionReadHarvest, in); err != nil {
			return nil, readHarvestOutput{}, err
		}
		return nil, readHarvestOutput{Harvest: &h}, nil
	}
	b, err := s.ops.HarvestFile(who, in.ID, in.Path)
	if err != nil {
		return nil, readHarvestOutput{}, err
	}
	if err := s.approve(ctx, who, ActionReadHarvest, in); err != nil {
		return nil, readHarvestOutput{}, err
	}
	if len(b) > maxFileBytes {
		return nil, readHarvestOutput{}, fmt.Errorf("%s is %d bytes, more than the %d one call returns", in.Path, len(b), maxFileBytes)
	}
	out := readHarvestOutput{Path: in.Path, Encoding: "utf8", Content: string(b)}
	if !utf8.Valid(b) {
		out.Encoding, out.Content = "base64", base64.StdEncoding.EncodeToString(b)
	}
	return nil, out, nil
}

// listAgents lists only the agents the caller may see: an agent the caller may
// not see is left out, as if it did not exist.
func (s *Server) listAgents(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, listAgentsOutput, error) {
	who := subject(req)
	out := listAgentsOutput{Agents: []AgentInfo{}}
	for _, a := range s.ops.Agents() {
		if access.Allowed(s.auth, who, access.List, access.AgentResource(a.Name, a.Tags)) {
			out.Agents = append(out.Agents, a)
		}
	}
	if err := s.approve(ctx, who, ActionList, nil); err != nil {
		return nil, listAgentsOutput{Agents: []AgentInfo{}}, err
	}
	return nil, out, nil
}

// listRecipes lists the recipes whose agents the caller may reach: an agent
// spawned from a recipe carries the recipe's tags, so a recipe is shown when one
// of those tags is in the caller's scope. A recipe out of reach is left out, as if
// it did not exist.
func (s *Server) listRecipes(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, listRecipesOutput, error) {
	who := subject(req)
	out := listRecipesOutput{Recipes: []RecipeInfo{}}
	rs, err := s.ops.Recipes()
	if err != nil {
		// The recipes are the operator's configuration, so only the operator is
		// told they could not be read; to anyone else there are none.
		if who.Kind == access.KindOperator {
			return nil, out, err
		}
		return nil, out, nil
	}
	for _, r := range rs {
		if access.Allowed(s.auth, who, access.ListRecipes, access.AgentResource("", r.Tags)) {
			out.Recipes = append(out.Recipes, r)
		}
	}
	if err := s.approve(ctx, who, ActionListRecipes, nil); err != nil {
		return nil, listRecipesOutput{Recipes: []RecipeInfo{}}, err
	}
	return nil, out, nil
}

type listChannelsOutput struct {
	Channels []ChannelInfo `json:"channels"`
}

var listChannelsTool = &mcp.Tool{
	Name:        ToolListChannels,
	Description: "List the node's channels: each one's name and kind, and the groups it serves with their member policy. A destination names a group as group:<name>.",
	Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
}

func (s *Server) listChannels(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, listChannelsOutput, error) {
	who := subject(req)
	if !s.isGovernor(who) {
		return nil, listChannelsOutput{Channels: []ChannelInfo{}}, fmt.Errorf("%w: only the governor lists channels", ErrDenied)
	}
	if err := s.approve(ctx, who, ActionListChannels, nil); err != nil {
		return nil, listChannelsOutput{Channels: []ChannelInfo{}}, err
	}
	out := listChannelsOutput{Channels: s.channels()}
	if out.Channels == nil {
		out.Channels = []ChannelInfo{}
	}
	return nil, out, nil
}

type sendInput struct {
	Name string `json:"name,omitempty" jsonschema:"the agent to send to; give this or tag"`
	Tag  string `json:"tag,omitempty" jsonschema:"send to every agent carrying this tag; give this or name"`
	Text string `json:"text" jsonschema:"the message"`
}

type sendOutput struct {
	Delivered []Delivered `json:"delivered"`
}

func (s *Server) sendMessage(ctx context.Context, req *mcp.CallToolRequest, in sendInput) (*mcp.CallToolResult, sendOutput, error) {
	if (in.Name == "") == (in.Tag == "") {
		return nil, sendOutput{}, errors.New("give exactly one of name and tag")
	}
	if in.Text == "" {
		return nil, sendOutput{}, errors.New("a message needs text")
	}
	target, byTag := in.Name, false
	if in.Tag != "" {
		target, byTag = in.Tag, true
	}
	who := subject(req)
	ds, err := s.ops.Send(ctx, who, byTag, target, in.Text, func() error { return s.approve(ctx, who, ActionRoute, in) })
	if ds == nil {
		ds = []Delivered{}
	}
	return nil, sendOutput{Delivered: ds}, err
}

type proposeInput struct {
	Command string `json:"command" jsonschema:"exactly one /pao command, on one line, as the operator would type it"`
}

type proposeOutput struct {
	Shown string `json:"shown" jsonschema:"the command as it was shown to the operator"`
}

var proposeTool = &mcp.Tool{
	Name: ToolPropose,
	Description: "Propose one exact /pao command to the operator whose message started your current turn. pao shows it to them privately, with a button that runs it as them; nothing runs unless they commit it. " +
		"Help and answers to approval questions cannot be proposed.",
}

// propose shows the caller's proposal. A subject whose grant was revoked since
// the tool was offered is refused as for a tool that does not exist.
func (s *Server) propose(ctx context.Context, req *mcp.CallToolRequest, in proposeInput) (*mcp.CallToolResult, proposeOutput, error) {
	who := subject(req)
	if !s.mayPropose(who) {
		return nil, proposeOutput{}, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", ToolPropose)}
	}
	if err := s.approve(ctx, who, ActionPropose, in); err != nil {
		return nil, proposeOutput{}, err
	}
	if err := s.ops.Propose(ctx, who, in.Command); err != nil {
		return nil, proposeOutput{}, err
	}
	return nil, proposeOutput{Shown: strings.TrimSpace(in.Command)}, nil
}

func (s *Server) mayPropose(who access.Subject) bool {
	return who.Kind == access.KindAgent && access.Allowed(s.auth, who, access.CallTool, access.ToolResource(ToolPropose, nil))
}
