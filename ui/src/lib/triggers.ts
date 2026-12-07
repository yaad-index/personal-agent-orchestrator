import type { Signal } from "./api";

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
      : "When you start it";
