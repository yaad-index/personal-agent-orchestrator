import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";

test("kept workdirs are separate from restart leftovers", async () => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, hmr: false } });
  try {
    const { leftGroups, reasons } = await server.ssrLoadModule("/src/lib/left.ts");
    const a = { name: "a", running: false, reason: "kept-harvest-incomplete" };
    const b = { name: "b", running: false, reason: "kept-removal-failed" };
    const c = { name: "c", running: false };
    const d = { name: "d", running: true, reason: "no-record" };
    assert.deepEqual(leftGroups([a, c, b, d]), [
      { title: "Kept working directories", kept: true, rows: [a, b] },
      { title: "Left by a restart", kept: false, rows: [c, d] },
    ]);
    assert.equal(leftGroups([a]).length, 1);
    assert.equal(reasons[a.reason], "harvest failed or incomplete");
    assert.equal(reasons[b.reason], "removal failed");
  } finally {
    await server.close();
  }
});
