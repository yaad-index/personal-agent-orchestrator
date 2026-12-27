package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yaad-index/personal-agent-orchestrator/internal/config"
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
	{"create_profile", config.Create, config.EditProfile, "Create a new named profile template in profiles_dir from a complete YAML mapping."},
	{"edit_profile", config.Replace, config.EditProfile, "Replace an existing profile template with a complete YAML mapping. Configured agents must still load."},
	{"remove_profile", config.Remove, config.EditProfile, "Remove an existing profile template. Configured agents must still load. Supply only the name."},
	{"create_tag", config.Create, config.EditTag, "Create a new tag from a YAML bundle mapping. Setting node, mode or groups requires node-root."},
	{"edit_tag", config.Replace, config.EditTag, "Replace an existing tag with a complete YAML bundle mapping. Changing or dropping node, mode or groups requires node-root."},
	{"remove_tag", config.Remove, config.EditTag, "Remove an existing tag. Removing node, mode or groups requires node-root. Supply only the name."},
}

type nodeInput struct {
	Name string `json:"name" jsonschema:"Profile or tag name without a path or extension"`
	YAML string `json:"yaml,omitempty" jsonschema:"Complete definition for create or edit without the outer name. Omit for remove."`
}

type nodeOutput struct {
	Unchanged bool   `json:"unchanged"`
	Applied   bool   `json:"applied"`
	Note      string `json:"note,omitempty"`
}

func (s *Server) syncNodeTools(o *offer, enabled bool) {
	if enabled == o.admin {
		return
	}
	o.admin = enabled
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
