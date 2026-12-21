package action

import "strings"

// MCP tool names in the gate are stable identifiers used in stored rules
// and standing authorization. A hook adapter translates its wire format
// to this spelling before the gate sees a call (ADR-0122).
const mcpPrefix = "mcp__"

// MCPToolPrefix is the namespace for one server's tools at the agent's hook.
func MCPToolPrefix(server string) string { return mcpPrefix + server + "__" }

// IsMCP reports whether name belongs to an MCP server's tool namespace.
func IsMCP(name string) bool { return strings.HasPrefix(name, mcpPrefix) }
