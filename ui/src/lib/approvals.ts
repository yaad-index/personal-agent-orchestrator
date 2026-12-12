// How the Approvals page sorts what it lists: calls of one capability sit in
// one group, so like requests are found together.

import type { Bundle } from "./api";
import { action, toolOf } from "./capabilities";

// Group is the calls of one capability: one upstream server's tools (all of
// its calls together, whichever of them a tag gives), or one other tool, such
// as the exec tool or one of the agent's own. tags are the tags that give the
// tools of its items.
export interface Group<T> {
  key: string;
  label: string;
  tags: string[];
  // server says the group is an upstream server's, whose items each name
  // their tool
  server: boolean;
  items: T[];
}

// carriers maps each tool, as the gate names it, to the tags that give it.
export function carriers(bundles: Bundle[]): Map<string, string[]> {
  const out = new Map<string, string[]>();
  for (const b of bundles) {
    const tools = new Set(b.tools);
    if (b.exec) tools.add("exec");
    for (const t of tools) out.set(action(t), [...(out.get(action(t)) ?? []), b.name]);
  }
  return out;
}

// upstream splits a proxied tool's gate name into its server and the tool on
// it; anything else is no upstream tool.
export function upstream(tool: string): { server: string; name: string } | null {
  if (!tool.startsWith("pao.")) return null;
  const [server, ...rest] = tool.slice(4).split("__");
  return rest.length ? { server, name: rest.join("__") } : null;
}

// grouped puts each item in its capability's group. Groups of an upstream
// server come first, then single tools, each in name order; items keep their
// order.
export function grouped<T extends { tool: string }>(items: T[], tagsOf: Map<string, string[]>): Group<T>[] {
  const groups = new Map<string, Group<T>>();
  for (const it of items) {
    const up = upstream(it.tool);
    const key = up ? "server:" + up.server : "tool:" + it.tool;
    let g = groups.get(key);
    if (!g) {
      g = { key, label: up ? up.server : toolOf(it), tags: [], server: !!up, items: [] };
      groups.set(key, g);
    }
    g.items.push(it);
    for (const t of tagsOf.get(it.tool) ?? []) if (!g.tags.includes(t)) g.tags.push(t);
  }
  const out = [...groups.values()];
  for (const g of out) g.tags.sort();
  return out.sort((a, b) => Number(b.server) - Number(a.server) || a.label.localeCompare(b.label));
}

// matches says whether every word of the filter is in one of the item's
// texts, ignoring case. An empty filter matches everything.
export function matches(filter: string, texts: (string | undefined)[]): boolean {
  const hay = texts.filter(Boolean).join("\n").toLowerCase();
  return filter
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => hay.includes(w));
}

// gist is what a question asks for, on one line: its request, without who
// asks and for which tool, which the page shows already.
export function gist(text: string): string {
  const first = text.split("\n", 1)[0];
  const run = first.indexOf(" wants to run ");
  const at = run >= 0 ? first.indexOf(": ", run) : -1;
  return at >= 0 ? first.slice(at + 2) : first;
}
