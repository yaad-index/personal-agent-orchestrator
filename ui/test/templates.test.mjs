import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";

test("templates group by whether they have a schedule, whatever else starts them", async () => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, hmr: false } });
  try {
    const { grouped, hasSchedule, whenText, withSchedule } = await server.ssrLoadModule("/src/lib/triggers.ts");
    const all = [
      { name: "nightly", signal: { kind: "time", daily: "02:00" } },
      { name: "hook", signal: { kind: "call" } },
      { name: "hook-daily", signal: { kind: "call", daily: "07:30" } },
      { name: "byhand", signal: { kind: "manual" } },
      { name: "byhand-weekly", signal: { kind: "manual", weekly: "Mon 09:00" } },
    ];
    const { scheduled, unscheduled } = grouped(all);
    assert.deepEqual(scheduled.map((t) => t.name), ["byhand-weekly", "hook-daily", "nightly"]);
    assert.deepEqual(unscheduled.map((t) => t.name), ["byhand", "hook"]);

    assert.equal(whenText({ kind: "manual" }), "When you start it");
    assert.equal(whenText({ kind: "call" }), "When another system calls pao with its key");
    assert.equal(whenText({ kind: "time", every: "6h" }), "Every 6h");
    assert.equal(whenText({ kind: "call", weekly: "Mon 09:00" }), "Every Mon at 09:00, or when another system calls pao with its key");

    // adding or removing a schedule keeps an outside call's key in place
    assert.deepEqual(withSchedule({ kind: "call" }, { daily: "07:30" }), { kind: "call", daily: "07:30" });
    assert.deepEqual(withSchedule({ kind: "call", daily: "07:30" }, null), { kind: "call" });
    assert.deepEqual(withSchedule({ kind: "time", daily: "07:30" }, null), { kind: "manual" });
    assert.equal(hasSchedule(withSchedule({ kind: "manual" }, { every: "1h" })), true);
  } finally {
    await server.close();
  }
});
