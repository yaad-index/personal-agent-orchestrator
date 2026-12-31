import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";

test("each dismissal removes one task from the attention list and count", async () => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, hmr: false } });
  try {
    const { blockingComment, needsAttention, retryable, terminal } = await server.ssrLoadModule("/src/lib/tasks.ts");
    const waiting = { status: "blocked", log: [
      { kind: "comment", by: "agent:a", at: "1", text: "Which folder?" },
      { kind: "status", by: "agent:a", at: "1", status: "blocked" },
      { kind: "log", text: "removed" },
    ] };
    assert.equal(needsAttention(waiting), true);
    assert.equal(blockingComment(waiting), "Which folder?");
    assert.equal(needsAttention({ ...waiting, status: "open" }), false);
    const tasks = [
      { status: "failed" },
      { status: "canceled" },
      { status: "blocked" },
      { status: "assigned", stalled: true },
      { status: "running", stalled: true },
    ];
    assert.equal(tasks.filter(needsAttention).length, tasks.length);
    for (const [i, task] of tasks.entries()) {
      task.dismissed = true;
      assert.deepEqual(tasks.filter(needsAttention), tasks.slice(i + 1));
      assert.equal(retryable(task.status), terminal(task.status));
    }
  } finally {
    await server.close();
  }
});
