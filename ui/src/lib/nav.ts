// The UI's two navigations (ADR-0076 point 1): the main one, by what a user
// does, and Advanced, the pages that show pao's own objects.

export interface NavItem {
  key: string;
  label: string;
  href: string;
  // what the page is for, in a sentence, on the Advanced index
  about?: string;
}

export const main: NavItem[] = [
  { key: "agents", label: "Agents", href: "#/agents" },
  { key: "people", label: "People", href: "#/access" },
  { key: "conversations", label: "Conversations", href: "#/conversations" },
  { key: "tasks", label: "Tasks", href: "#/tasks" },
  { key: "approvals", label: "Approvals", href: "#/approvals" },
  { key: "live", label: "Live", href: "#/watch" },
];

export const advanced: NavItem[] = [
  { key: "node", label: "This node", href: "#/node", about: "Its build, its agents' backends and accounts, and restarting pao." },
  { key: "updates", label: "Node updates", href: "#/updates", about: "Check for a newer release and install it on this node." },
  { key: "bindings", label: "Output routing", href: "#/bindings", about: "Where each agent's output goes, and which agent answers each conversation by default." },
  { key: "tags", label: "Tags", href: "#/tags", about: "Each tag, what it lets its carriers use, its rules, and who carries it." },
  { key: "profiles", label: "Profiles and templates", href: "#/profiles", about: "How each agent is started: its backend, model and working directory." },
  { key: "launch-profiles", label: "Launch profiles", href: "#/launch-profiles", about: "The kinds of temporary agent this node can start." },
  { key: "skills", label: "Skills", href: "#/skills", about: "The instructions agents can be given, from the node's skills source." },
  { key: "harvests", label: "Harvests", href: "#/harvests", about: "What temporary agents left behind when they were ended." },
  { key: "rejected", label: "Turned-away messages", href: "#/rejected", about: "Every message pao did not act on, why, and what it said." },
  { key: "caveats", label: "Caveats", href: "#/caveats", about: "What pao does not enforce on this node, for every agent and for each one." },
];

// section is the main navigation entry a page belongs to: its own, or
// Advanced for an object page.
export function section(page: string): string {
  const path = page.split("?")[0];
  if (path === "agents") return "agents";
  if (path === "access") return "people";
  if (path === "conversations" || path === "channels") return "conversations";
  if (path === "approvals") return "approvals";
  if (path === "watch" || path.startsWith("watch/")) return "live";
  if (path === "tasks" || path.startsWith("tasks/")) return "tasks";
  if (path === "triggers" || path.startsWith("triggers/")) return "tasks";
  return "advanced";
}
