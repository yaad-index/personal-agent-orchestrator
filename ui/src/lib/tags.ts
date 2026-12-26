import type { Tag } from "./api";

// What a tag picker offers: a task's or trigger's tags must be ones its owner
// holds; a profile may carry any tag the node knows, or a new one.
export type TagMode = "held" | "known";

export interface TagRow {
  name: string;
  // note marks a tag that is chosen but would not be offered, or one nothing
  // here runs; empty for a plain choice.
  note: string;
  warn: boolean;
}

// The name a tag must have, as pao checks it.
export const tagName = /^[a-z0-9][a-z0-9_-]*$/;

// rows is what the picker lists: the tags offered, then any tag it has held
// that is not offered, so a value is never silently dropped, marked.
export function rows(known: Tag[], mode: TagMode, kept: string[], added: string[]): TagRow[] {
  const byName = new Map(known.map((t) => [t.name, t]));
  const out: TagRow[] = [];
  const listed = new Set<string>();
  for (const t of known) {
    if (mode === "held" && (!t.held || !t.registered)) continue;
    listed.add(t.name);
    out.push({ name: t.name, note: "", warn: false });
  }
  for (const name of [...kept, ...added]) {
    if (listed.has(name)) continue;
    listed.add(name);
    const t = byName.get(name);
    let note = "";
    if (added.includes(name)) note = "new";
    else if (!t) note = "not known here";
    else if (mode === "held" && !t.registered) note = "unregistered";
    else if (mode === "held" && !t.held) note = "you no longer hold it";
    out.push({ name, note, warn: note !== "" && note !== "new" });
  }
  return out;
}
// tagDiff is the change that takes a person's tags from before to after: the
// tags to add and the tags to remove, each in the order they are listed.
export function tagDiff(before: string[], after: string[]): { add: string[]; remove: string[] } {
  const was = new Set(before);
  const now = new Set(after);
  return {
    add: [...now].filter((t) => !was.has(t)),
    remove: [...was].filter((t) => !now.has(t)),
  };
}
