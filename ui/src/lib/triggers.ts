import type { Signal } from "./api";

// signalText says when a trigger fires, in words.
export const signalText = (s: Signal) =>
  s.kind === "time" ? (s.every ? `every ${s.every}` : `daily at ${s.daily}`) : s.kind === "call" ? "by a call" : "by hand";
