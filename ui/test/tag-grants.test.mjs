import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";

const bare = { name: "t", declared: true, tools: [], groups: [], agents: [], tasks: [], tool_info: [], skills: [], unattended: false, granted: [], users: [], mounts: [], secrets: [], ssh: [], launch_tools: [] };

test("a tag's summary counts every grant, not only its tools", async () => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, hmr: false, ws: false } });
  try {
    const { grantCounts, injectText, standaloneExec } = await server.ssrLoadModule("/src/lib/capabilities.ts");
    assert.deepEqual(grantCounts(bare), [], "a tag that gives nothing counts nothing");
    const ops = { ...bare, tools: ["exec"] };
    assert.deepEqual(grantCounts(ops), ["1 tool"], "a tag that lists exec without an exec block still gives the tool");
    assert.equal(standaloneExec(ops), true, "and is shown as the standalone tool, with no hosts of its own");
    assert.equal(standaloneExec({ ...ops, exec: { hosts: ["h1"], allow: [], deny: [] } }), false, "a tag with its own exec block shows its hosts instead");
    assert.deepEqual(grantCounts({ ...bare, ssh: [{ host: "git.example", key: "git" }] }), ["1 SSH destination"], "a tag with no tools still says what it gives");
    assert.deepEqual(
      grantCounts({
        ...bare,
        tools: ["a__b", "exec"],
        exec: { hosts: ["h1", "h2"], allow: [], deny: [] },
        ssh: [{ host: "x", key: "a" }, { host: "y", key: "b" }],
        launch_tools: ["WebFetch"],
        skills: [{ name: "s" }],
        mounts: [{ folder: "/f", mode: "ro", at: "f" }],
        secrets: [{ name: "k" }],
        env_names: ["A", "B"],
        groups: [{ name: "g" }],
        mode: "auto",
        sandbox: "read-only",
        loopback: true,
        task_admin: true,
        node: "admin",
      }),
      ["1 tool", "2 hosts", "2 SSH destinations", "1 launch tool", "1 skill", "1 folder", "1 secret", "2 variables", "1 danger group", "auto mode", "read-only sandbox", "local listeners", "task admin", "node admin"],
    );
    assert.equal(injectText({ name: "k" }), "");
    assert.equal(injectText({ inject_hosts: ["api.example"], inject_env: "TOKEN" }), "filled in for api.example; placeholder in TOKEN");
  } finally {
    await server.close();
  }
});
