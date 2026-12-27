import assert from "node:assert/strict";
import test from "node:test";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import { createServer } from "vite";

test("tag details render only assigned names and omit empty lists", async () => {
  const server = await createServer({ configFile: false, plugins: [svelte()], server: { middlewareMode: true, hmr: false, ws: false } });
  try {
    const { render } = await server.ssrLoadModule("svelte/server");
    const { default: TagNames } = await server.ssrLoadModule("/src/components/TagNames.svelte");
    const html = (props) => render(TagNames, { props }).body;
    assert.doesNotMatch(html({}), /Secrets|Environment variables|<code/);
    assert.doesNotMatch(html({ secrets: [], env: [] }), /Secrets|Environment variables|<code/);
    assert.doesNotMatch(html({ secrets: ["read"] }), /Environment variables/);
    assert.doesNotMatch(html({ env: ["REGION"] }), /Secrets/);
    const both = html({ secrets: ["read", "write"], env: ["REGION"] });
    assert.match(both, />Secrets<.*>read<\/code>.*>write<\/code>.*>Environment variables<.*>REGION<\/code>/s);
  } finally {
    await server.close();
  }
});
