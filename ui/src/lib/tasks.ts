import type { TaskStatus } from "./api";

// Terminal statuses end a task; nothing more happens to it.
export const terminal = (s: TaskStatus) => s === "done" || s === "failed" || s === "canceled";

// A status that wants the operator's eye is shown as a warning.
export const warns = (s: TaskStatus) => s === "blocked" || s === "failed" || s === "paused";

// A task that ended abnormally, failed or canceled, may be retried: put back
// to open and dispatched again.
export const retryable = (s: TaskStatus) => s === "failed" || s === "canceled";

// A task that wants the operator's attention for a problem: it failed, was
// canceled, or is stuck. A paused task has its own Resume.
export const problem = (s: TaskStatus) => s === "failed" || s === "canceled" || s === "blocked";

// needsAttention adds a run whose assignee has gone quiet; it drops out once
// the assignee is active again, as the server stops reporting it stalled.
// A failed task the operator dismissed no longer needs attention.
export const needsAttention = (t: { status: TaskStatus; stalled?: boolean; dismissed?: boolean }) =>
  (problem(t.status) && !(t.status === "failed" && t.dismissed)) || (!!t.stalled && !terminal(t.status));

// A failed task not yet dismissed may be dismissed from needs attention.
export const dismissable = (t: { status: TaskStatus; dismissed?: boolean }) => t.status === "failed" && !t.dismissed;

// list splits a comma- or newline-separated field into its entries.
export const list = (v: string) =>
  v
    .split(/[,\n]/)
    .map((s) => s.trim())
    .filter(Boolean);

// editOf is the edit that takes a task's text to the draft: only the fields
// that differ, so an edit never rewrites a field nobody changed. Tags are
// edited only on a task that is itself a draft (ADR-0115 point 2).
export function editOf(
  t: { title: string; description: string; done: string; how?: string; tags?: string[] },
  d: { title: string; description: string; done: string; how: string; tags?: string[] },
) {
  const out: { title?: string; description?: string; done?: string; how?: string; tags?: string[] } = {};
  if (d.title !== t.title) out.title = d.title;
  if (d.description !== t.description) out.description = d.description;
  if (d.done !== t.done) out.done = d.done;
  if (d.how !== (t.how ?? "")) out.how = d.how;
  if (d.tags && d.tags.join(",") !== (t.tags ?? []).join(",")) out.tags = d.tags;
  return out;
}

// statusText says where a task stands, in words.
export function statusText(s: TaskStatus, assignee?: string): string {
  switch (s) {
    case "draft":
      return "draft, not handed out";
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
