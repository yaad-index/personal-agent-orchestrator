import type { Signal, Trigger } from "./api";

// signalText says when a trigger fires, in words.
export const signalText = (s: Signal) =>
  s.kind === "time"
    ? s.every
      ? `every ${s.every}`
      : s.weekly
        ? `weekly on ${s.weekly.replace(" ", " at ")}`
        : `daily at ${s.daily}`
    : s.kind === "call"
      ? "by a call"
      : "by hand";

// isTemplate says whether a trigger is a template: fired by hand, and making
// a task rather than sending a reminder.
export const isTemplate = (t: Trigger) => t.signal.kind === "manual" && !t.notify && !!t.task;

// whenText says when a trigger starts something, as a sentence's opening.
export const whenText = (s: Signal) =>
  s.kind === "time"
    ? s.every
      ? `Every ${s.every}`
      : s.weekly
        ? `Every ${s.weekly.replace(" ", " at ")}`
        : `Every day at ${s.daily}`
    : s.kind === "call"
      ? "When another system calls pao with its key"
      : "By hand";
