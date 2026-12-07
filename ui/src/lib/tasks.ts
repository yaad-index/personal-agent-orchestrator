import type { TaskStatus } from "./api";

// Terminal statuses end a task; nothing more happens to it.
export const terminal = (s: TaskStatus) => s === "done" || s === "failed" || s === "canceled";

// A status that wants the operator's eye is shown as a warning.
export const warns = (s: TaskStatus) => s === "blocked" || s === "failed" || s === "paused";

// list splits a comma- or newline-separated field into its entries.
export const list = (v: string) =>
  v
    .split(/[,\n]/)
    .map((s) => s.trim())
    .filter(Boolean);

// editOf is the edit that takes a task's text to the draft: only the fields
// that differ, so an edit never rewrites a field nobody changed.
export function editOf(t: { title: string; description: string; done: string; how?: string }, d: { title: string; description: string; done: string; how: string }) {
  const out: { title?: string; description?: string; done?: string; how?: string } = {};
  if (d.title !== t.title) out.title = d.title;
  if (d.description !== t.description) out.description = d.description;
  if (d.done !== t.done) out.done = d.done;
  if (d.how !== (t.how ?? "")) out.how = d.how;
  return out;
}

// statusText says where a task stands, in words.
export function statusText(s: TaskStatus, assignee?: string): string {
  switch (s) {
    case "open":
      return "waiting for an agent";
    case "assigned":
      return assignee ? `given to ${assignee}` : "given to an agent";
    case "running":
      return assignee ? `${assignee} is on it` : "being worked on";
    case "blocked":
      return "stuck";
    case "paused":
      return "paused";
    case "done":
      return "done";
    case "failed":
      return "failed";
    case "canceled":
      return "canceled";
  }
}
