import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";

test("launch choices use registered tags independently of running agents", async () => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, hmr: false } });
  try {
    const { rows } = await server.ssrLoadModule("/src/lib/tags.ts");
    const tags = [
      { name: "available", registered: true, held: true, carried: false },
      { name: "stale", registered: false, held: true, carried: true },
      { name: "unheld", registered: true, held: false, carried: true },
    ];
    assert.deepEqual(rows(tags, "held", [], []), [{ name: "available", note: "", warn: false }]);
    assert.deepEqual(rows(tags, "held", ["stale"], [])[1], { name: "stale", note: "unregistered", warn: true });
    assert.equal(rows(tags, "known", [], []).length, 3);
  } finally {
    await server.close();
  }
});
