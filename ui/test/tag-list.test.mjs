import assert from "node:assert/strict";
import test from "node:test";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import { createServer } from "vite";

const bare = { name: "t", declared: true, tools: [], groups: [], agents: [], tasks: [], tool_info: [], skills: [], unattended: false, granted: [], users: [], mounts: [], secrets: [], ssh: [], launch_tools: [] };

// big carries many tools, so a page that opened every tag would push the
// next one far down.
const tools = Array.from({ length: 40 }, (_, i) => `books__tool_${i}`);
const big = {
  ...bare,
  name: "Books",
  tools,
  tool_info: tools.map((name) => ({ name, server: "books", risk: "read" })),
  mounts: [{ folder: "/vault/books", mode: "rw", at: "books" }],
  skills: [{ name: "shelve", description: "How to shelve" }],
  groups: [{ name: "writes", level: "red", tools: ["books__tool_1"], matches: [], commands: [] }, { name: "reads", level: "yellow", tools: [], matches: [], commands: [] }],
};
const empty = { ...bare, name: "plain", declared: false };
// execOnly is an exec-only tag as the daemon sends it: exec in its tools and
// tool_info, and two hosts in its exec block.
const execOnly = {
  ...bare,
  name: "shell",
  tools: ["exec"],
  tool_info: [{ name: "exec", command: true }],
  exec: { hosts: ["ops@10.0.0.1", "ops@10.0.0.2"], allow: [], deny: [] },
  requires: ["audit"],
};
const broken = { ...bare, name: "ops", skills: [{ name: "deploy", missing: true }, { name: "roll", missing: true }] };

async function withServer(fn) {
  const server = await createServer({ configFile: false, plugins: [svelte()], server: { middlewareMode: true, hmr: false, ws: false } });
  try {
    await fn(server);
  } finally {
    await server.close();
  }
}

test("a tag's compact row counts what it gives, and warns of what its details would", async () => {
  await withServer(async (server) => {
    const { matchesName, summaryText, tagWarnings } = await server.ssrLoadModule("/src/lib/capabilities.ts");
    assert.equal(summaryText(big), "40 tools · 1 skill · 1 folder · 2 danger groups");
    assert.equal(summaryText({ ...bare, tools: ["a__b"], skills: [{ name: "s" }] }), "1 tool · 1 skill", "singular, and no zero counts");
    assert.equal(summaryText(empty), "gives nothing");
    assert.equal(summaryText(execOnly), "1 tool", "exec counts as the tool the details list, with no host count");
    assert.deepEqual(tagWarnings(broken), ["2 skills not found"]);
    assert.deepEqual(tagWarnings({ ...broken, skills: [{ name: "deploy", missing: true }] }), ["1 skill not found"]);
    assert.deepEqual(tagWarnings({ ...broken, skills_error: "no index.yaml" }), ["skills unreadable"], "an unreadable source, not every skill missing");
    assert.deepEqual(tagWarnings(big), []);
    assert.equal(matchesName(big, ""), true);
    assert.equal(matchesName(big, "  ok "), true, "ignoring case and the spaces around it");
    assert.equal(matchesName(big, "OOKS"), true);
    assert.equal(matchesName(big, "ops"), false);
  });
});

test("the Tags list shows each tag collapsed, and an opened one in full", async () => {
  await withServer(async (server) => {
    const { render } = await server.ssrLoadModule("svelte/server");
    const { default: TagList } = await server.ssrLoadModule("/src/components/TagList.svelte");
    const html = (props) => render(TagList, { props }).body;
    const list = [big, empty, broken, execOnly];

    const closed = html({ list });
    assert.doesNotMatch(closed, /admin-only/);
    assert.match(html({ list: [{ ...big, admin_only: true }] }), />admin-only<\/span>/);
    assert.equal(closed.match(/aria-expanded="false"/g)?.length, 4, "every tag starts closed");
    assert.doesNotMatch(closed, /aria-expanded="true"|aria-controls|books__tool_0|\/vault\/books|How to shelve/, "no long list before a tag is opened");
    assert.match(closed, /<span class="name[^"]*">Books<\/span> <span class="summary[^"]*">40 tools · 1 skill · 1 folder · 2 danger groups<\/span>/);
    assert.match(closed, /gives nothing<\/span>.*>empty<\/span>/s, "an empty tag is easy to tell");
    assert.match(closed, />2 skills not found<\/span>/);
    assert.match(closed, />4 tags<\/span>/);
    assert.match(closed, /<span class="name[^"]*">shell<\/span> <span class="summary[^"]*">1 tool<\/span>/, "an exec-only tag's row counts its one tool");
    assert.doesNotMatch(closed, /hosts?</);
    assert.doesNotMatch(closed, /Show all|Close all/);

    const opened = html({ list, opened: ["Books"] });
    assert.match(opened, /aria-expanded="true" aria-controls="tag-details-Books"/);
    assert.match(opened, /id="tag-details-Books"/);
    for (const detail of ["books__tool_0", "books__tool_39", "from books", "/vault/books", "How to shelve", "writes", "Close all"]) {
      assert.ok(opened.includes(detail), `an opened tag shows ${detail}`);
    }
    assert.equal(opened.match(/aria-expanded="false"/g)?.length, 3, "the others stay closed");
    const shell = html({ list, opened: ["shell"] });
    assert.equal(shell.match(/<li[^>]*><code[^>]*>exec<\/code>/g)?.length, 1, "the opened exec-only tag lists the one tool its row counts");
    assert.match(shell, /<h3[^>]*>Requires<\/h3>.*must also carry:<\/span> audit/s, "an opened tag lists the tags it requires");
    assert.doesNotMatch(opened, />Requires</, "a tag that requires none shows no Requires section");
    const ssh = html({ list: [{ ...execOnly, ssh: [{ host: "build.example:22", key: "services" }, { host: "files.example:2222", key: "monitor" }] }], opened: ["shell"] });
    assert.match(ssh, /<h3[^>]*>SSH<\/h3>.*build\.example:22 \(key services\), files\.example:2222 \(key monitor\)/s, "an opened tag shows each ssh host with its key");

    const filtered = html({ list, filter: "OPS" });
    assert.match(filtered, />1 of 4 tags<\/span>/);
    assert.match(filtered, /Show all/);
    assert.doesNotMatch(filtered, />Books</);
    assert.match(filtered, />ops<\/span>/);

    const none = html({ list, filter: "zzz" });
    assert.match(none, /No tag's name contains “zzz”/);
    assert.doesNotMatch(none, /No tags yet/);
    assert.match(html({ list: [] }), /No tags yet/, "no tags is told apart from no match");
    assert.doesNotMatch(html({ list: [] }), /Filter by name/);
  });
});
