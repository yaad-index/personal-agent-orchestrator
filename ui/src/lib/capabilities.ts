// What an agent can do, said plainly (ADR-0076 points 2 and 3): each tag it
// carries turned into statements, each with every deny and ask rule on what
// it states. The wording is simplified; the set of rules never is.

import type { Bundle, ExecAllow, ExecDeny, Fence } from "./api";

export interface Statement {
  kind: "tool" | "exec" | "skill" | "unattended";
  // what it can do, in a sentence
  text: string;
  // a second line: how a use is decided
  note?: string;
  // the tag that gives it
  via: string;
  // every deny and ask rule on it
  fences: Fence[];
  // exec only: the commands admitted and refused, rule by rule
  allow?: string[];
  deny?: string[];
}

export interface Capabilities {
  statements: Statement[];
  // tags it carries that give it nothing
  bare: string[];
}

// action is a tool's name as the gate judges its calls.
export const action = (tool: string) => "pao." + tool;

function toolText(name: string, server?: string): string {
  const [srv, ...rest] = name.split("__");
  const tool = rest.join("__") || name;
  return `Use ${tool} from ${server ?? srv}`;
}

function riskNote(risk?: string): string {
  return risk === "read"
    ? "Runs without asking you: it only reads."
    : "Asks you first, unless you said always for that exact request or a task is running on its own.";
}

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

// capabilities are what carrying tags gives, by the bundles that define them,
// each statement with the fences on its tool.
export function capabilities(tags: string[], bundles: Bundle[], fences: Fence[]): Capabilities {
  const by = new Map(bundles.map((b) => [b.name, b]));
  const on = (tool: string) => fences.filter((f) => f.tool === action(tool));
  const out: Capabilities = { statements: [], bare: [] };
  for (const tag of tags) {
    const b = by.get(tag);
    let gave = false;
    for (const [i, name] of (b?.tools ?? []).entries()) {
      const info = b!.tool_info[i];
      if (info?.command || name === "exec") continue;
      out.statements.push({ kind: "tool", text: toolText(name, info?.server), note: riskNote(info?.risk), via: tag, fences: on(name) });
      gave = true;
    }
    if (b?.exec) {
      for (const host of b.exec.hosts) {
        out.statements.push({
          kind: "exec",
          text: `Run commands on ${host}`,
          note: "Asks you first. A command these rules allow may also run in a task running on its own; one they refuse never runs.",
          via: tag,
          fences: on("exec"),
          allow: b.exec.allow.map(allowText),
          deny: b.exec.deny.map(denyText),
        });
      }
      gave = true;
    } else if (b?.tools.includes("exec")) {
      out.statements.push({ kind: "exec", text: "Use the command tool, on no host yet", note: "Hosts come only from a tag that names them.", via: tag, fences: on("exec") });
      gave = true;
    }
    for (const s of b?.skills ?? []) {
      out.statements.push({ kind: "skill", text: s.missing ? `Knows ${s.name} (not found in the skills source)` : `Knows ${s.name}`, note: s.description, via: tag, fences: [] });
      gave = true;
    }
    if (b?.unattended) {
      out.statements.push({
        kind: "unattended",
        text: `Tasks tagged ${tag} may run on their own`,
        note: "A task you own whose tags are all cleared like this one runs without asking you, within what its tags allow.",
        via: tag,
        fences: [],
      });
    }
    if (!gave) out.bare.push(tag);
  }
  return out;
}

// unplaced are the fences no statement shows: on tools none of the agents
// has, and on built-in tools such as the shell. They are listed on their own
// so the page shows every rule.
export function unplaced(fences: Fence[], shown: Statement[]): Fence[] {
  const seen = new Set(shown.flatMap((s) => s.fences));
  return fences.filter((f) => !seen.has(f));
}

// toolOf is the tool a fence is on, as a person reads it.
export function toolOf(f: { tool: string }): string {
  const t = f.tool.startsWith("pao.") ? f.tool.slice(4) : f.tool;
  if (t === "exec") return "Running commands on hosts";
  if (t === "Bash") return "The agent's own shell";
  const [srv, ...rest] = t.split("__");
  return rest.length ? `${rest.join("__")} from ${srv}` : t;
}

// A Group is what one tag gives, with a count of every restriction inside,
// so a folded group still shows that a deny or ask exists.
export interface Group {
  via: string;
  statements: Statement[];
  summary: string[];
  asks: number;
  denies: number;
}

const counted = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

// groups gathers the statements by the tag that gives them, in the order the
// tags first appear.
export function groups(statements: Statement[]): Group[] {
  const by = new Map<string, Statement[]>();
  for (const s of statements) by.set(s.via, [...(by.get(s.via) ?? []), s]);
  return [...by].map(([via, ss]) => {
    const n = (k: Statement["kind"]) => ss.filter((s) => s.kind === k).length;
    // a rule on a tool with several hosts sits on each host's statement: count it once
    const fences = [...new Map(ss.flatMap((s) => s.fences).map((f) => [JSON.stringify(f), f])).values()];
    const refused = new Set(ss.flatMap((s) => s.deny ?? []));
    const asks = fences.filter((f) => f.effect === "ask").length;
    const denies = fences.filter((f) => f.effect === "deny").length + refused.size;
    const summary: string[] = [];
    if (n("tool")) summary.push(counted(n("tool"), "tool", "tools"));
    if (n("exec")) summary.push(counted(n("exec"), "host", "hosts"));
    if (n("skill")) summary.push(counted(n("skill"), "skill", "skills"));
    if (n("unattended")) summary.push("can run on its own");
    return { via, statements: ss, summary, asks, denies };
  });
}
