import type { Command } from "./api";

// word writes one shell word so it reads back as itself.
const word = (s: string) => (/^[A-Za-z0-9_@%+=:,./-]+$/.test(s) ? s : `'${s.replace(/'/g, `'\\''`)}'`);

// commandLine writes a command the way it would be typed: where it runs, its
// environment and wrappers, then the program and its arguments. It is for
// reading only; the gate matches the components, not this text.
export function commandLine(c: Command): string {
  const parts: string[] = [];
  for (const e of c.env ?? []) parts.push(`${e.name}=${word(e.value)}`);
  if (c.sudo) parts.push(c.sudo_user ? `sudo -u ${word(c.sudo_user)}` : "sudo");
  for (const v of c.via ?? []) parts.push([v.name, ...(v.args ?? [])].map(word).join(" "));
  parts.push(word(c.binary));
  if (c.script) parts.push(word(c.script));
  for (const a of c.args ?? []) parts.push(word(a));
  for (const r of c.redirects ?? []) parts.push(`${r.fd ?? ""}${r.op}${word(r.target)}`);
  const line = parts.join(" ");
  if (!c.host) return line;
  const where = c.user ? `${c.user}@${c.host}` : c.host;
  const hops = (c.hops ?? []).map((h) => (h.user ? `${h.user}@${h.host}` : h.host));
  return `on ${where}${hops.length > 1 ? ` (via ${hops.slice(0, -1).join(", ")})` : ""}: ${line}`;
}
