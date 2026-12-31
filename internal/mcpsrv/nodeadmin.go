package mcpsrv

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/apitypes"
	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodelog"
)

// Mounts provides the mount operations exposed by the administration tools.
type Mounts interface {
	Mounts(agent string) apitypes.MountsJSON
	// CleanMounts removes only approved mounts that are still leftovers.
	CleanMounts(approved []apitypes.LeftoverJSON) (apitypes.MountCleanJSON, error)
}

// WithMounts offers list_mounts and clean_mounts to an agent carrying a
// management tag, through the node administration gate (ADR-0144).
func WithMounts(m Mounts) Option { return func(s *Server) { s.mounts = m } }

type listMountsInput struct {
	Agent string `json:"agent,omitempty" jsonschema:"Only this agent's mounts. Omit for every agent's."`
}

type cleanMountsInput struct{}

func (s *Server) addMountTools(o *offer) {
	mcp.AddTool(o.srv, &mcp.Tool{Name: nodeadmin.KindListMounts, Description: "List the folders tags mount into running agents, each with its agent, tags, folder, at path and mode; the changes to an agent's mounts that wait for its next restart, as a running agent's mounts never change while it runs; and the leftovers no live agent owns, which clean_mounts removes. Reads through the node administration gate.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, req *mcp.CallToolRequest, in listMountsInput) (*mcp.CallToolResult, apitypes.MountsJSON, error) {
			out, err := s.admin.ReadMounts(ctx, subject(req), in.Agent)
			if err != nil {
				return nil, apitypes.MountsJSON{}, err
			}
			m := s.mounts.Mounts(in.Agent)
			s.admin.Finish(ctx, subject(req), out, nil)
			return nil, m, nil
		})
	mcp.AddTool(o.srv, &mcp.Tool{Name: nodeadmin.KindCleanMounts, Description: "Remove the leftovers mounts left behind that no live agent owns: empty mount points pao made, records of what was mounted in an agent that no longer runs, and holds on a folder for one. It never touches what is in a folder. The node administration gate is shown everything it will remove and asked first."},
		func(ctx context.Context, req *mcp.CallToolRequest, _ cleanMountsInput) (*mcp.CallToolResult, apitypes.MountCleanJSON, error) {
			approved := s.mounts.Mounts("").Leftovers
			var shown []string
			for _, l := range approved {
				where := l.Path
				if where == "" {
					where = l.Folder
				}
				shown = append(shown, l.Kind+" of "+l.Agent+": "+where)
			}
			out, err := s.admin.CleanMounts(ctx, subject(req), shown)
			if err != nil {
				return nil, apitypes.MountCleanJSON{}, err
			}
			res, err := s.mounts.CleanMounts(approved)
			if err == nil && len(res.Errors) > 0 {
				err = errors.New(strings.Join(res.Errors, "; "))
			}
			s.admin.Finish(ctx, subject(req), out, err)
			return nil, res, nil
		})
}

// WithNodeAdmin offers management tools only while the caller carries a
// management tag. The service rechecks that authority at the gate and apply.
func WithNodeAdmin(service *nodeadmin.Service, applied func()) Option {
	return func(s *Server) { s.admin = service; s.adminApplied = applied }
}

type nodeTool struct {
	name        string
	edit        config.Edit
	change      func(config.Edit, string, string) config.Change
	description string
}

var nodeTools = []nodeTool{
	{"create_account", config.Create, config.EditAccount, "Create an account. Supply metered and any reader settings. Login and credentials require node-root."},
	{"edit_account", config.Replace, config.EditAccount, "Replace an account in full. Changing or removing credentials, login, workspace_id or login_owner requires node-root."},
	{"remove_account", config.Remove, config.EditAccount, "Remove an account by name. Accounts with login or credentials require node-root."},
	{"create_channel", config.Create, config.EditChannel, "Create a channel named person/channel. Supply id, provider and target. Operator channels require node-root."},
	{"edit_channel", config.Replace, config.EditChannel, "Replace a channel named person/channel, retaining its id. Operator channels require node-root."},
	{"remove_channel", config.Remove, config.EditChannel, "Remove a channel by person/channel. Operator channels require node-root."},
	{"set_routes", config.Replace, config.EditRoutes, "Replace the named person's routes with streams, bindings and defaults. Use {} to clear. Operator routes require node-root."},
	{"create_person", config.Create, config.EditPerson, "Create a person with a mapping of non-secret settings. Use {} for an empty record. Handles, tags and operator status require node-root."},
	{"edit_person", config.Replace, config.EditPerson, "Patch the named person's base_channel, skills, operator, handles or tags. Omitted settings stay unchanged. Handles, tags and operator status require node-root."},
	{"create_profile", config.Create, config.EditProfile, "Create a new named profile in profiles_dir from a complete YAML mapping."},
	{"edit_profile", config.Replace, config.EditProfile, "Replace an existing profile with a complete YAML mapping."},
	{"remove_profile", config.Remove, config.EditProfile, "Remove an existing profile. Supply only the name."},
	{"create_tag", config.Create, config.EditTag, "Create a new tag from a YAML bundle mapping. Setting node, mode or groups requires node-root."},
	{"edit_tag", config.Replace, config.EditTag, "Replace an existing tag with a complete YAML bundle mapping. Changing or dropping node, mode or groups requires node-root."},
	{"remove_tag", config.Remove, config.EditTag, "Remove an existing tag. Removing node, mode or groups requires node-root. Supply only the name."},
	{"set_node_setting", config.Set, setOrRemove(config.EditNodeSetting), "Set one top-level key of pao.yaml that has no tool of its own (" + strings.Join(config.SettingKeys, ", ") + ") to the YAML value given, whole; omit yaml to remove it, back to its default. hosts, listen and mcp_bindable stay the operator's. A key that holds a credential, a path pao trusts, the network fence or what runs without the gate requires node-root; the gate is told which and why."},
}

// rootNodeTools change the node's keys alone (ADR-0137 point 1), so they are
// offered only while the caller carries a node-root tag.
var rootNodeTools = []nodeTool{
	{"set_danger_group", config.Set, config.EditDangerGroup, "Create or replace one of the node's danger groups under gate.groups with its complete YAML mapping: level, description (needed for red), and tools, commands, flagged or matches. A group named as one pao ships replaces it."},
	{"remove_danger_group", config.Remove, config.EditDangerGroup, "Remove one of the node's danger groups from gate.groups, so pao's shipped group of that name, if any, applies again. Supply only the name."},
	{"set_gate_setting", config.Set, setOrRemove(config.EditGateSetting), "Set one setting of gate (" + strings.Join(config.GateSettings, ", ") + ") to the YAML value given, whole; omit yaml to remove it, back to its default. Danger groups are set with set_danger_group."},
}

// setOrRemove is a set of name to the YAML given, or its removal when none is.
func setOrRemove(edit func(config.Edit, string, string) config.Change) func(config.Edit, string, string) config.Change {
	return func(e config.Edit, name, text string) config.Change {
		if e == config.Set && strings.TrimSpace(text) == "" {
			return edit(config.Remove, name, "")
		}
		return edit(e, name, text)
	}
}

type readTagInput struct {
	Name string `json:"name,omitempty" jsonschema:"Tag to read. Omit to list all defined tags."`
}

type nodeInput struct {
	Name string `json:"name" jsonschema:"Target name, or person/channel for channel tools"`
	YAML string `json:"yaml,omitempty" jsonschema:"YAML mapping for the selected operation. Omit for removal."`
}

type nodeOutput struct {
	Unchanged bool   `json:"unchanged"`
	Applied   bool   `json:"applied"`
	Note      string `json:"note,omitempty"`
}

// ToolRestartNode is an agent's asking to restart the node (ADR-0137 point 4).
const ToolRestartNode = nodeadmin.KindRestart

type restartInput struct {
	Reason string `json:"reason" jsonschema:"Why the node is to restart, shown to the operator at the gate"`
}

type restartOutput struct {
	Restarting bool   `json:"restarting"`
	Note       string `json:"note"`
}

// mcpUpstreamTool is a node-root agent's act on a proxied URL MCP server
// (ADR-0138 point 1). These are offered only while the caller carries a
// node-root tag; the service checks that again at the gate and the write.
type mcpUpstreamTool struct {
	name        string
	edit        config.Edit
	description string
}

const mcpUpstreamCommon = " Only a URL server is managed here: an entry with an oauth credential, a command, secret_env, or a per_agent, view or forms mark stays the operator's and is refused, as is turning an entry into one. " +
	"A binding names a credential by name only (secret: <name> or credential_env: <VAR>), never its value, and only one the operator marked bindable to MCP servers. " +
	"The change goes to the node administration gate whole, with the old and new URL and every grant and standing rule keyed on the server's name, which follow it to the new endpoint. " +
	"MCP servers are taken at start: the change is written and takes effect at next restart, which is its own act (restart_node)."

var mcpUpstreamTools = []mcpUpstreamTool{
	{nodeadmin.KindCreateMCPUpstream, config.Create, "Create a proxied URL MCP server under mcp_upstreams from a complete YAML entry: url, and optionally secret or credential_env, header and tools." + mcpUpstreamCommon},
	{nodeadmin.KindEditMCPUpstream, config.Replace, "Replace a proxied URL MCP server's entry in full with a complete YAML entry. A binding the entry does not restate is dropped, so moving a binding to a new URL needs it restated in the same edit." + mcpUpstreamCommon},
	{nodeadmin.KindRemoveMCPUpstream, config.Remove, "Remove a proxied URL MCP server, and its binding with it. Supply only the name." + mcpUpstreamCommon},
}

// secretTools are a node-root agent's acts on secret entries (ADR-0137 point
// 6). An entry never carries a value: the result says where the operator puts
// it, and check_secret checks it once they have.
var secretTools = []nodeTool{
	{nodeadmin.KindCreateSecret, config.Create, config.EditSecret, "Create a secret entry under secrets from a YAML mapping: env (a variable in pao's environment) or file (a path under secrets/ beside pao.yaml), and optionally inject (hosts and env, for the egress proxy to put it into an agent's calls to those hosts) and tags (the tags that give it)." + secretCommon},
	{nodeadmin.KindEditSecret, config.Replace, config.EditSecret, "Replace a secret entry in full with a YAML mapping as create_secret takes." + secretCommon},
	{nodeadmin.KindRemoveSecret, config.Remove, config.EditSecret, "Remove a secret entry. Supply only the name. Its value, a file or a variable, is left where it is."},
}

const secretCommon = " Never put the value in it: the operator sets the value at the machine, and the result's fill says the exact file or variable, which the operator is also told. A secret marked bindable to MCP servers is the operator's alone. Secret entries are taken at start, so the change takes effect at next restart (restart_node)."

type secretOutput struct {
	nodeOutput
	// Fill says where the operator puts the entry's value.
	Fill string `json:"fill,omitempty"`
}

// ToolCheckSecret checks the value the operator set for a secret entry.
const ToolCheckSecret = nodeadmin.KindCheckSecret

type checkSecretInput struct {
	Name string `json:"name" jsonschema:"The secret entry to check"`
}

// ToolUpdateNode is an agent's asking to update the node's build (ADR-0137
// point 4).
const ToolUpdateNode = nodeadmin.KindUpdate

// nodeAdminReads are the node-admin tools that only read the node's
// configuration, each offered with ReadOnlyHint set. A read is not a change
// to the node (ADR-0137 point 3 levels the changes), so each is read as a read
// at the gate: the node-admin danger group's pattern passes over it, and it
// runs unasked as any read does (ADR-0090).
var nodeAdminReads = []string{nodeadmin.KindReadTag, nodeadmin.KindListMounts}

// NodeAdminReadRules are the builtin gate rules reading each node-admin read
// act as a read.
func NodeAdminReadRules() []gate.Rule {
	rules := make([]gate.Rule, 0, len(nodeAdminReads))
	for _, kind := range nodeAdminReads {
		rules = append(rules, gate.Rule{Tool: nodeadmin.Action(config.NodeAdmin, kind), Risk: gate.RiskRead})
	}
	return rules
}

type updateInput struct {
	Version string `json:"version" jsonschema:"The pao release tag to install, such as pao-v1.2.3, or latest for the newest published release"`
}

type updateOutput struct {
	Updating bool   `json:"updating"`
	Version  string `json:"version"`
	Note     string `json:"note"`
}

func (s *Server) syncNodeTools(o *offer, enabled, root bool) {
	s.syncMCPUpstreamTools(o, enabled && root)
	if enabled == o.admin {
		return
	}
	o.admin = enabled
	if !enabled {
		o.srv.RemoveTools("operate_node")
	} else if s.admin.Operator != nil {
		mcp.AddTool(o.srv, &mcp.Tool{Name: "operate_node", Description: "One gated operator action on this node. Supply name for {name}, query and body as in the local API. " + s.admin.Operations}, func(ctx context.Context, req *mcp.CallToolRequest, in nodeadmin.OperatorInput) (*mcp.CallToolResult, map[string]any, error) {
			v, err := s.admin.Operator(ctx, subject(req), in)
			return nil, map[string]any{"result": v}, err
		})
	}
	if !enabled {
		o.srv.RemoveTools(nodeadmin.KindReadLog, ToolRestartNode, ToolUpdateNode, nodeadmin.KindReadTag, nodeadmin.KindListMounts, nodeadmin.KindCleanMounts)
	} else if s.admin.Store != nil {
		mcp.AddTool(o.srv, &mcp.Tool{Name: nodeadmin.KindReadTag, Description: "List defined tag names or supply name to read one complete YAML bundle for edit_tag. Reads the saved configuration through the node administration gate. Secret bindings are listed separately by name only.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
			func(ctx context.Context, req *mcp.CallToolRequest, in readTagInput) (*mcp.CallToolResult, config.TagRead, error) {
				result, err := s.admin.ReadTag(ctx, subject(req), in.Name)
				return nil, result, err
			})
	}
	if enabled && s.admin.LogDir != "" {
		mcp.AddTool(o.srv, &mcp.Tool{Name: nodeadmin.KindReadLog, Description: "Read recent node events. Last 100 matches by default (max 1000), inclusive RFC3339 since/until, minimum level INFO/WARN/ERROR and literal text.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in nodelog.Filter) (*mcp.CallToolResult, nodelog.Result, error) {
			result, err := s.admin.ReadLog(ctx, subject(req), in)
			return nil, result, err
		})
	}
	if enabled && s.mounts != nil {
		s.addMountTools(o)
	}
	if enabled && s.admin.UpdateNode != nil {
		mcp.AddTool(o.srv, &mcp.Tool{Name: ToolUpdateNode, Description: "Ask to update the node's build to a pao release: pao downloads that release's binary, verifies its checksum, keeps the running one as a backup, runs the new build's configuration upgrades and starts it, " +
			"putting the configuration and the backup back and starting the previous build again if the new one fails to migrate or does not come up serving. Every agent, you included, keeps running across it; pao's tools are back once it is up, and pao tells you what came of it then. " +
			"Name a release tag (pao-vMAJOR.MINOR.PATCH, pao-v0.35.0 or later) or \"latest\", which is looked up first so the gate shows the exact version to be installed. " +
			"It goes to the node administration gate as its own act, apart from configuration changes and from restart_node. " +
			"It is refused when the configuration on disk would not start the node, and by the same loop guard as restart_node, which counts it as a restart."},
			func(ctx context.Context, req *mcp.CallToolRequest, in updateInput) (*mcp.CallToolResult, updateOutput, error) {
				out, err := s.admin.Update(ctx, subject(req), in.Version)
				if err != nil {
					return nil, updateOutput{}, err
				}
				version, _ := out.Detail["version"].(string)
				return nil, updateOutput{Updating: true, Version: version, Note: "the update was allowed and the node is installing it; allowed is not done: pao tells you once it is back whether it now runs " + version + " or rolled back"}, nil
			})
	}
	if enabled && s.admin.RestartNode != nil {
		mcp.AddTool(o.srv, &mcp.Tool{Name: ToolRestartNode, Description: "Ask to restart the node: pao stops and starts again, and every agent, you included, keeps running across it; pao's tools are back once it is up. " +
			"It goes to the node administration gate as its own act, apart from any configuration change, so a change written \"takes effect at next restart\" is applied only by asking for this. " +
			"It is refused when the configuration on disk would not start the node, and by a restart-loop guard: not within a few minutes of the last restart an agent asked for, nor more than a few in an hour."},
			func(ctx context.Context, req *mcp.CallToolRequest, in restartInput) (*mcp.CallToolResult, restartOutput, error) {
				if _, err := s.admin.Restart(ctx, subject(req), in.Reason); err != nil {
					return nil, restartOutput{}, err
				}
				return nil, restartOutput{Restarting: true, Note: "the node is restarting; you keep running, and pao's tools are back once it is up"}, nil
			})
	}
	for _, tool := range nodeTools {
		if !enabled {
			o.srv.RemoveTools(tool.name)
			continue
		}
		s.addNodeTool(o, tool)
	}
}

// addNodeTool offers tool, each call a write through the node administration
// gate.
func (s *Server) addNodeTool(o *offer, tool nodeTool) {
	mcp.AddTool(o.srv, &mcp.Tool{Name: tool.name, Description: tool.description + " Every change goes to the node administration gate."},
		func(ctx context.Context, req *mcp.CallToolRequest, in nodeInput) (*mcp.CallToolResult, nodeOutput, error) {
			out, err := s.admin.Write(ctx, subject(req), tool.name, tool.change(tool.edit, in.Name, in.YAML))
			if err != nil {
				return nil, nodeOutput{}, err
			}
			if out.Result.Applied && s.adminApplied != nil {
				s.adminApplied()
			}
			return nil, nodeOutput{Unchanged: out.Unchanged, Applied: out.Result.Applied, Note: out.Result.Note}, nil
		})
}

func (s *Server) syncMCPUpstreamTools(o *offer, enabled bool) {
	if enabled == o.root {
		return
	}
	o.root = enabled
	for _, tool := range rootNodeTools {
		if !enabled {
			o.srv.RemoveTools(tool.name)
			continue
		}
		s.addNodeTool(o, tool)
	}
	for _, tool := range secretTools {
		if !enabled {
			o.srv.RemoveTools(tool.name)
			continue
		}
		mcp.AddTool(o.srv, &mcp.Tool{Name: tool.name, Description: tool.description + " Every change goes to the node administration gate."},
			func(ctx context.Context, req *mcp.CallToolRequest, in nodeInput) (*mcp.CallToolResult, secretOutput, error) {
				out, err := s.admin.Write(ctx, subject(req), tool.name, tool.change(tool.edit, in.Name, in.YAML))
				if err != nil {
					return nil, secretOutput{}, err
				}
				if out.Result.Applied && s.adminApplied != nil {
					s.adminApplied()
				}
				res := secretOutput{nodeOutput: nodeOutput{Unchanged: out.Unchanged, Applied: out.Result.Applied, Note: out.Result.Note}}
				if !out.Unchanged {
					res.Fill = s.admin.FillSecret(ctx, subject(req), tool.name, in.Name)
				}
				return nil, res, nil
			})
	}
	if !enabled {
		o.srv.RemoveTools(nodeadmin.KindCheckSecret)
	} else {
		mcp.AddTool(o.srv, &mcp.Tool{Name: nodeadmin.KindCheckSecret, Description: "Check the value the operator set for a secret entry, without ever returning it: that its file exists, is a regular file readable by pao's user, is not empty and has no whitespace or newline before or after the value (or that pao read its variable at start, non-empty and clean), and, for an entry with inject hosts, that each host does not refuse (401 or 403) a test request carrying it: a GET of the host's root with the value as a Bearer token, sent through the egress proxy as the running node holds the entry. " +
			"It goes to the node administration gate, as it sends the value to those hosts. Problems says what is wrong and what to do."},
			func(ctx context.Context, req *mcp.CallToolRequest, in checkSecretInput) (*mcp.CallToolResult, nodeadmin.SecretCheck, error) {
				res, err := s.admin.CheckSecret(ctx, subject(req), in.Name)
				return nil, res, err
			})
	}
	for _, tool := range mcpUpstreamTools {
		if !enabled {
			o.srv.RemoveTools(tool.name)
			continue
		}
		mcp.AddTool(o.srv, &mcp.Tool{Name: tool.name, Description: tool.description},
			func(ctx context.Context, req *mcp.CallToolRequest, in nodeInput) (*mcp.CallToolResult, nodeOutput, error) {
				out, err := s.admin.WriteMCPUpstream(ctx, subject(req), tool.edit, in.Name, in.YAML)
				if err != nil {
					return nil, nodeOutput{}, err
				}
				if out.Result.Applied && s.adminApplied != nil {
					s.adminApplied()
				}
				return nil, nodeOutput{Unchanged: out.Unchanged, Applied: out.Result.Applied, Note: out.Result.Note}, nil
			})
	}
}
