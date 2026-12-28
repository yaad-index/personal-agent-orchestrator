package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
	"github.com/yaad-index/personal-agent-orchestrator/internal/gate"
	"github.com/yaad-index/personal-agent-orchestrator/internal/nodeadmin"
)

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
	{"create_profile", config.Create, config.EditProfile, "Create a new named profile template in profiles_dir from a complete YAML mapping."},
	{"edit_profile", config.Replace, config.EditProfile, "Replace an existing profile template with a complete YAML mapping. Configured agents must still load."},
	{"remove_profile", config.Remove, config.EditProfile, "Remove an existing profile template. Configured agents must still load. Supply only the name."},
	{"create_tag", config.Create, config.EditTag, "Create a new tag from a YAML bundle mapping. Setting node, mode or groups requires node-root."},
	{"edit_tag", config.Replace, config.EditTag, "Replace an existing tag with a complete YAML bundle mapping. Changing or dropping node, mode or groups requires node-root."},
	{"remove_tag", config.Remove, config.EditTag, "Remove an existing tag. Removing node, mode or groups requires node-root. Supply only the name."},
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

// ToolUpdateNode is an agent's asking to update the node's build (ADR-0137
// point 4).
const ToolUpdateNode = nodeadmin.KindUpdate

// nodeAdminReads are the node-admin tools that only read the node's
// configuration, each offered with ReadOnlyHint set. A read is not a change
// to the node (ADR-0137 point 3 levels the changes), so each is read as a read
// at the gate: the node-admin danger group's pattern passes over it, and it
// runs unasked as any read does (ADR-0090).
var nodeAdminReads = []string{nodeadmin.KindReadTag}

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
		o.srv.RemoveTools(ToolRestartNode, ToolUpdateNode, nodeadmin.KindReadTag)
	} else if s.admin.Store != nil {
		mcp.AddTool(o.srv, &mcp.Tool{Name: nodeadmin.KindReadTag, Description: "List defined tag names or supply name to read one complete YAML bundle for edit_tag. Reads the saved configuration through the node administration gate. Secret bindings are listed separately by name only.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
			func(ctx context.Context, req *mcp.CallToolRequest, in readTagInput) (*mcp.CallToolResult, config.TagRead, error) {
				result, err := s.admin.ReadTag(ctx, subject(req), in.Name)
				return nil, result, err
			})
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
}

func (s *Server) syncMCPUpstreamTools(o *offer, enabled bool) {
	if enabled == o.root {
		return
	}
	o.root = enabled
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
