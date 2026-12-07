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
  { key: "conversations", label: "Conversations", href: "#/conversations" },
  { key: "tasks", label: "Tasks", href: "#/tasks" },
  { key: "approvals", label: "Approvals", href: "#/approvals" },
  { key: "live", label: "Live", href: "#/watch" },
];

export const advanced: NavItem[] = [
  { key: "node", label: "This node", href: "#/node", about: "Its build, its agents' backends and accounts, and restarting pao." },
  { key: "access", label: "People and access", href: "#/access", about: "The people pao knows, their chat accounts, invitations, and every access grant as it is stored." },
  { key: "triggers", label: "Schedules and triggers", href: "#/triggers", about: "What starts a task by itself: a time, a call from outside, or by hand." },
  { key: "bindings", label: "Output routing", href: "#/bindings", about: "Where each agent's output goes, and which agent answers each conversation by default." },
  { key: "tags", label: "Tags", href: "#/tags", about: "Each tag, what it lets its carriers use, its rules, and who carries it." },
  { key: "profiles", label: "Profiles and templates", href: "#/profiles", about: "How each agent is started: its backend, model and working directory." },
  { key: "recipes", label: "Recipes", href: "#/recipes", about: "The kinds of temporary agent this node can start." },
  { key: "skills", label: "Skills", href: "#/skills", about: "The instructions agents can be given, from the node's skills source." },
  { key: "harvests", label: "Harvests", href: "#/harvests", about: "What temporary agents left behind when they were ended." },
  { key: "rejected", label: "Turned-away messages", href: "#/rejected", about: "Every message pao did not act on, why, and what it said." },
  { key: "nodes", label: "Other nodes", href: "#/nodes", about: "The pao nodes this one is connected to." },
];

// section is the main navigation entry a page belongs to: its own, or
// Advanced for an object page.
export function section(page: string): string {
  const path = page.split("?")[0];
  if (path === "agents") return "agents";
  if (path === "conversations" || path === "channels") return "conversations";
  if (path === "approvals") return "approvals";
  if (path === "watch" || path.startsWith("watch/")) return "live";
  if (path === "tasks" || path.startsWith("tasks/")) return "tasks";
  return "advanced";
}
