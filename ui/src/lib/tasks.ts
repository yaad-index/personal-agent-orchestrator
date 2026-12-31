import type { Task, TaskStatus } from "./api";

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
// Dismissal applies to every reason for attention, including a stalled run.
export const needsAttention = (t: { status: TaskStatus; stalled?: boolean; dismissed?: boolean }) =>
  !t.dismissed && (problem(t.status) || (!!t.stalled && !terminal(t.status)));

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
      return "blocked";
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

// A report appends its comment before its status. Ignore earlier questions.
export function blockingComment(t: Task) {
  if (t.status !== "blocked") return;
  const entries = [...(t.log ?? [])].reverse();
  const block = entries.find((e) => e.status === "blocked");
  return block && entries.find((e) => e.kind === "comment" && e.by === block.by && e.at === block.at)?.text;
}
