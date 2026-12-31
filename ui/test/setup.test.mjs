import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";

test("setup follows the node owner's own reachable channel through claim and restart", async () => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, hmr: false } });
  try {
    const { setupSteps } = await server.ssrLoadModule("/src/lib/setup.ts");
    const config = { owner: "", providers: [], channels: [] };
    const people = [{ name: "other", operator: true, reaches: "chat" }];
    const accounts = [];
    const steps = () => setupSteps(config, people, accounts).join("\n");
    assert.match(steps(), /Set owner.*\n.*bot token/);
    assert.match(steps(), /\/register.*\n.*\/claim/);
    config.owner = "admin";
    config.providers.push({ name: "bot", credential: { resolves: true } });
    config.channels.push({ name: "chat", owner: "other", provider: "bot", applied: true });
    assert.match(steps(), /operator/);
    const owner = { name: "admin", operator: true, reaches: "local" };
    people.push(owner);
    accounts.push({ subject: "admin", channel: "bot" });
    assert.equal(setupSteps(config, people, accounts).length, 1);
    assert.match(steps(), /\/claim/);
    const chat = { name: "mine", owner: "admin", provider: "bot", applied: false };
    config.channels.push(chat);
    assert.match(steps(), /Restart/);
    chat.applied = true;
    assert.ok(steps());
    owner.reaches = "mine";
    assert.equal(steps(), "");
    owner.operator = false;
    assert.match(steps(), /operator/);
    owner.operator = true;
    config.providers.push({ name: "unused", credential: { resolves: true } });
    config.providers[0].credential.resolves = false;
    assert.match(steps(), /credential for bot/);
    config.providers[0].credential.resolves = true;
    accounts.length = 0;
    assert.match(steps(), /link admin/);
  } finally {
    await server.close();
  }
});
