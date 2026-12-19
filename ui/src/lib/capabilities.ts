// What a tag gives and the rules on it, said plainly (ADR-0076 points 2 and
// 3). The wording is simplified; the set of rules never is.

import type { ExecAllow, ExecDeny, Fence, TagMount } from "./api";

// action is a tool's name as the gate judges its calls.
export const action = (tool: string) => "pao." + tool;

// allowText is an exec rule as words: the program, the subcommands it may
// take, and whom it may run as.
export function allowText(a: ExecAllow): string {
  let s = a.binary;
  if (a.subcommands?.length) s += " " + a.subcommands.join(" | ");
  const extra: string[] = [];
  if (a.any_flags) extra.push("any options");
  else if (a.flags?.length || (a.options && Object.keys(a.options).length)) extra.push("options " + [...(a.flags ?? []), ...Object.keys(a.options ?? {})].join(" "));
  if (a.args?.length) extra.push("arguments matching " + a.args.join(", "));
  if (a.env?.length) extra.push("setting " + a.env.join(", "));
  if (a.via?.length) extra.push("through " + a.via.join(", "));
  if (a.redirects?.length) extra.push("redirecting " + a.redirects.join(", "));
  if (a.sudo) extra.push(a.sudo === "root" ? "also as root" : `also as ${a.sudo}`);
  return extra.length ? `${s} (${extra.join("; ")})` : s;
}

// denyText is a deny rule as words. Every part it names is said: a deny
// matches more than it seems, never less.
export function denyText(d: ExecDeny): string {
  const parts = [d.binary];
  if (d.subcommands?.length) parts.push("with " + d.subcommands.join(" or "));
  if (d.flags?.length) parts.push("with " + d.flags.join(" or "));
  if (d.args?.length) parts.push("with an argument matching " + d.args.join(" or "));
  if (d.sudo) parts.push(d.sudo === "any" ? "under sudo" : `as ${d.sudo}`);
  return parts.join(" ");
}

// fenceText says when a rule applies and what it does.
export function fenceText(f: Fence): string {
  const what = f.effect === "deny" ? "Never" : "Always asks you first";
  if (f.input) return `${what} for exactly this request:`;
  if (!f.match) return `${what}, for every request.`;
  return `${what} when the request matches:`;
}

export function fenceSource(f: Fence): string {
  return f.source === "tag" ? `rule on the ${f.tag} tag` : "rule in this node's policy";
}

// toolOf is the tool a fence is on, as a person reads it.
export function toolOf(f: { tool: string }): string {
  const t = f.tool.startsWith("pao.") ? f.tool.slice(4) : f.tool;
  if (t === "exec") return "Running commands on hosts";
  if (t === "Bash") return "The agent's own shell";
  const [srv, ...rest] = t.split("__");
  return rest.length ? `${rest.join("__")} from ${srv}` : t;
}

// mountText is a folder's mode as words: whether an agent carrying the tag
// may change it there, and whether others may at the same time.
export function mountText(m: TagMount): string {
  if (m.mode === "ro") return "read-only";
  return m.concurrent ? "read-write, shared" : "read-write, one agent at a time";
}
