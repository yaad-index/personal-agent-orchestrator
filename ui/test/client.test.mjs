import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";

test("the shared client keeps admin routes and session headers", async (t) => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, hmr: false } });
  t.after(() => server.close());
  const admin = await server.ssrLoadModule("/src/lib/api.ts");
  const { client } = await server.ssrLoadModule("/src/lib/client.ts");
  const paths = [];
  t.mock.method(globalThis, "fetch", async (path, options) => {
    paths.push(path);
    assert.equal(options.credentials, "same-origin");
    assert.equal(options.headers["X-Pao-UI"], "1");
    return new Response(null, { status: 204 });
  });

  await admin.login("token");
  await admin.node();
  await client("/other")("GET", "/example");
  assert.deepEqual(paths, ["/ui/api/login", "/v1/node", "/other/example"]);
  assert.equal(admin.harvestFileURL("a/b", "c d"), "/v1/harvests/a%2Fb/file?path=c+d");
});
