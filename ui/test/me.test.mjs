import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";

test("the user UI calls only its own API, as the page's own calls", async (t) => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, hmr: false } });
  t.after(() => server.close());
  const me = await server.ssrLoadModule("/src/lib/userApi.ts");
  const { watch } = await server.ssrLoadModule("/src/lib/watch.ts");
  const calls = [];
  t.mock.method(globalThis, "fetch", async (path, options) => {
    calls.push([options.method ?? "GET", path, options.body ? JSON.parse(options.body) : undefined]);
    assert.equal(options.credentials, "same-origin");
    assert.equal(options.headers["X-Pao-UI"], "1");
    if (String(path).includes("/watch")) {
      return new Response("event: line\ndata: {\"text\":\"hi\"}\n\n", { status: 200, headers: { "Content-Type": "text/event-stream" } });
    }
    return new Response(null, { status: 204 });
  });

  await me.askCode("alice");
  await me.signIn("alice", "1234-5678");
  await me.agents();
  await me.launch("writer", "alice-chat", "", ["work"]);
  await me.agentAction("a/b", "restart");
  await me.launchOptions();
  await me.conversations();
  await me.tasks();
  await me.task("t-1");
  await me.questions();
  await me.answer("q1", "deny", "not now");
  await me.signOut();
  const lines = [];
  await assert.rejects(watch("a/b", 1, 0, (l) => lines.push(l.text), new AbortController().signal, me.watchURL("a/b")), /the watch ended/);

  assert.deepEqual(calls, [
    ["POST", "/me/api/code", { name: "alice" }],
    ["POST", "/me/api/signin", { name: "alice", code: "1234-5678" }],
    ["GET", "/me/api/agents", undefined],
    ["POST", "/me/api/agents", { profile: "writer", channel: "alice-chat", name: "", tags: ["work"] }],
    ["POST", "/me/api/agents/a%2Fb/restart", undefined],
    ["GET", "/me/api/launch", undefined],
    ["GET", "/me/api/conversations", undefined],
    ["GET", "/me/api/tasks", undefined],
    ["GET", "/me/api/tasks/t-1", undefined],
    ["GET", "/me/api/questions", undefined],
    ["POST", "/me/api/questions/q1", { decision: "deny", reason: "not now", scope: "" }],
    ["POST", "/me/api/signout", undefined],
    ["GET", "/me/api/agents/a%2Fb/watch?level=1", undefined],
  ]);
  assert.deepEqual(lines, ["hi"]);
  for (const [, path] of calls) assert.ok(String(path).startsWith("/me/api/"), path);
});

test("the sign-in asks for a name first, and never for a password", async (t) => {
  const server = await createServer({ configFile: false, plugins: [svelte()], server: { middlewareMode: true, hmr: false } });
  t.after(() => server.close());
  const { render } = await server.ssrLoadModule("svelte/server");
  const { default: SignIn } = await server.ssrLoadModule("/src/me/SignIn.svelte");
  const { body } = render(SignIn, { props: { onSignedIn() {} } });
  assert.match(body, /Send me a code/);
  assert.match(body, /one-time code/);
  assert.doesNotMatch(body, /type="password"/);
});
