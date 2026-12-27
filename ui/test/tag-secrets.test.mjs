import assert from "node:assert/strict";
import test from "node:test";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import { createServer } from "vite";

test("tag details render only assigned names and omit empty lists", async () => {
  const server = await createServer({ configFile: false, plugins: [svelte()], server: { middlewareMode: true, hmr: false, ws: false } });
  try {
    const { render } = await server.ssrLoadModule("svelte/server");
    const { default: TagSecrets } = await server.ssrLoadModule("/src/components/TagSecrets.svelte");
    const html = (names) => render(TagSecrets, { props: { names } }).body;
    assert.doesNotMatch(html(undefined), /Secret|<code/);
    assert.doesNotMatch(html([]), /Secret|<code/);
    assert.match(html(["read"]), />Secret<.*>read<\/code>/s);
    assert.match(html(["read", "write"]), />Secrets<.*>read<\/code>.*>write<\/code>/s);
  } finally {
    await server.close();
  }
});
