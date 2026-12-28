import type { Signal, Trigger } from "./api";

// A trigger is one kind of task template, launched three ways: by hand at any
// time, by an outside call with its key (a call signal), and on a schedule.
// The schedule is a property of the template, so a template moves between the
// scheduled and unscheduled groups by gaining or losing one.

// hasSchedule reports whether a template starts on its own at times.
export const hasSchedule = (s: Signal) => !!(s.every || s.daily || s.weekly);

// scheduleText says when a scheduled template starts on its own; "" for none.
export const scheduleText = (s: Signal) =>
  s.every
    ? `Every ${s.every}`
    : s.weekly
      ? `Every ${s.weekly.replace(" ", " at ")}`
      : s.daily
        ? `Every day at ${s.daily}`
        : "";

// whenText says when a trigger starts something, as a sentence's opening.
export const whenText = (s: Signal) => {
  const at = scheduleText(s);
  const called = s.kind === "call" ? "when another system calls pao with its key" : "";
  if (at && called) return `${at}, or ${called}`;
  if (at) return at;
  if (called) return called[0].toUpperCase() + called.slice(1);
  return "When you start it";
};

// grouped splits templates into those with a schedule and those without,
// each by name.
export const grouped = (all: Trigger[]) => {
  const byName = (a: Trigger, b: Trigger) => a.name.localeCompare(b.name);
  return {
    scheduled: all.filter((t) => hasSchedule(t.signal)).sort(byName),
    unscheduled: all.filter((t) => !hasSchedule(t.signal)).sort(byName),
  };
};

// withSchedule is a template's signal with its schedule set, or removed when
// at is null, keeping how else it starts. A legacy time signal, which cannot
// stand without a schedule, becomes a manual one: started by hand, as it
// always could be.
export const withSchedule = (s: Signal, at: { every?: string; daily?: string; weekly?: string } | null): Signal => {
  const kind = s.kind === "call" ? "call" : "manual";
  return at ? { kind, ...at } : { kind };
};
