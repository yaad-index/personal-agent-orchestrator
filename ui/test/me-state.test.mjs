import assert from "node:assert/strict";
import test from "node:test";
import { createServer } from "vite";
import { svelte } from "@sveltejs/vite-plugin-svelte";

// load gives the test a Board and a MeSession that are disposed when it ends,
// so a read the test leaves out does not hold its deadline timer past it.
async function load(t) {
  const server = await createServer({ configFile: false, plugins: [svelte()], server: { middlewareMode: true, hmr: false } });
  t.after(() => server.close());
  const state = await server.ssrLoadModule("/src/lib/me.svelte.ts");
  const api = await server.ssrLoadModule("/src/lib/userApi.ts");
  class Board extends state.Board {
    constructor(...args) {
      super(...args);
      t.after(() => this.dispose());
    }
  }
  class MeSession extends state.MeSession {
    constructor(...args) {
      super(...args);
      t.after(() => this.dispose());
    }
  }
  return { ...state, ...api, Board, MeSession };
}

// later returns a promise and the functions that settle it, for an answer
// that arrives when the test says.
function later() {
  let resolve, reject;
  const promise = new Promise((res, rej) => ((resolve = res), (reject = rej)));
  return { promise, resolve, reject };
}

const settle = () => new Promise((r) => setTimeout(r, 0));

test("a rejected code says so and asks for a new one, not that the node is down", async (t) => {
  const { codeRefused, signIn, APIError, unanswered } = await load(t);
  t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  const err = await signIn("alice", "0000-0000").catch((e) => e);
  assert.match(codeRefused(err), /did not work.*ask for a new one/);
  assert.equal(codeRefused(new APIError(429, "too many codes")), "too many codes");
  assert.equal(codeRefused(new TypeError("fetch failed")), unanswered);
});

test("only a 401 from the session check shows the sign-in", async (t) => {
  const { MeSession, Unauthorized } = await load(t);
  let answer = () => Promise.reject(new TypeError("fetch failed"));
  const s = new MeSession({ session: () => answer(), signOut: async () => {}, questions: async () => [] });
  await s.check();
  assert.equal(s.phase, "unavailable");
  assert.match(s.error, /did not answer/);
  answer = async () => ({ person: "alice" });
  await s.check();
  assert.equal(s.phase, "in");
  assert.equal(s.me.person, "alice");
  assert.equal(s.error, "");
  answer = () => Promise.reject(new Unauthorized());
  await s.check();
  assert.equal(s.phase, "out");
});

test("a failed sign-out stays signed in and says so; a confirmed one signs out", async (t) => {
  const { MeSession, APIError, Unauthorized } = await load(t);
  let out = () => Promise.reject(new TypeError("fetch failed"));
  const s = new MeSession({ session: async () => ({}), signOut: () => out(), questions: async () => [] });
  s.enter({ person: "alice" });
  await s.leave();
  assert.equal(s.phase, "in");
  assert.equal(s.me.person, "alice");
  assert.match(s.error, /^Not signed out: The node did not answer/);
  out = () => Promise.reject(new APIError(500, "store down"));
  await s.leave();
  assert.equal(s.phase, "in");
  assert.match(s.error, /store down/);
  out = async () => {};
  await s.leave();
  assert.equal(s.phase, "out");
  assert.equal(s.me, null);
  assert.equal(s.error, "");
  // a session already over counts as signed out
  s.enter({ person: "alice" });
  out = () => Promise.reject(new Unauthorized());
  await s.leave();
  assert.equal(s.phase, "out");
});

test("a late answer for the last person reaches neither the next person's badge nor their session", async (t) => {
  const { MeSession, Unauthorized } = await load(t);
  const pending = [];
  const s = new MeSession({
    session: async () => ({}),
    signOut: async () => {},
    questions: () => {
      const l = later();
      pending.push(l);
      return l.promise;
    },
  });
  s.enter({ person: "alice" });
  const alicesLost = s.lost;
  const alicesCount = s.onCount;
  assert.equal(pending.length, 1);
  await s.leave();
  assert.equal(s.waiting, 0);

  s.enter({ person: "bob" });
  assert.equal(s.waiting, 0);
  // alice's badge count and a 401 for her session arrive only now
  pending[0].resolve([1, 2, 3]);
  await settle();
  assert.equal(s.waiting, 0);
  alicesCount().set(5);
  assert.equal(s.waiting, 0);
  alicesLost(new Unauthorized());
  assert.equal(s.phase, "in");
  assert.equal(s.me.person, "bob");

  pending[1].resolve([1]);
  await settle();
  assert.equal(s.waiting, 1);

  // a count started for bob that fails with a 401 after he left does nothing
  s.count();
  await s.leave();
  s.enter({ person: "carol" });
  pending[2].reject(new Unauthorized());
  await settle();
  assert.equal(s.phase, "in");
  assert.equal(s.me.person, "carol");
  // the current person's own 401 signs them out
  s.lost(new Unauthorized());
  assert.equal(s.phase, "out");
});

test("a sign-out that answers after a new sign-in leaves the new session alone", async (t) => {
  const { MeSession } = await load(t);
  const slow = later();
  const s = new MeSession({ session: async () => ({}), signOut: () => slow.promise, questions: async () => [] });
  s.enter({ person: "alice" });
  const leaving = s.leave();
  // a second click while the first is on its way sends nothing more
  await s.leave();
  assert.equal(s.leaving, true);
  s.enter({ person: "bob" });
  slow.resolve();
  await leaving;
  assert.equal(s.phase, "in");
  assert.equal(s.me.person, "bob");
});

test("each action runs under its own key, and a running key does not start twice", async (t) => {
  const { Board } = await load(t);
  const b = new Board(async () => [], () => {});
  const launch = later();
  let launches = 0;
  const first = b.act("launch", () => {
    launches++;
    return launch.promise;
  });
  assert.equal(b.busy("launch"), true);
  // a lifecycle action while the launch is on its way neither waits for it nor frees it
  assert.equal(await b.act("alice-1", async () => {}), true);
  assert.equal(b.busy("launch"), true);
  assert.equal(b.busy("alice-1"), false);
  assert.equal(b.idle, false);
  assert.equal(await b.act("launch", async () => launches++), false);
  assert.equal(launches, 1);
  launch.resolve();
  assert.equal(await first, true);
  assert.equal(b.idle, true);
});

test("a refresh that works clears the last failed refresh, but not a failed action", async (t) => {
  const { Board, APIError, Unauthorized } = await load(t);
  let answer = () => Promise.reject(new TypeError("fetch failed"));
  const lost = [];
  const b = new Board(() => answer(), (err) => lost.push(err));
  await b.refresh();
  assert.match(b.stale, /did not answer/);
  assert.equal(b.loaded, false);
  assert.equal(await b.act("alice-1", () => Promise.reject(new APIError(409, "already running")), "alice-1"), false);
  assert.equal(b.error, "alice-1: already running");

  answer = async () => [{ name: "alice-1" }];
  await b.refresh();
  assert.equal(b.stale, "");
  assert.equal(b.loaded, true);
  assert.deepEqual(b.list, [{ name: "alice-1" }]);
  assert.equal(b.error, "alice-1: already running");

  // a 401 goes to the session, and the page shows no error for it
  answer = () => Promise.reject(new Unauthorized());
  await b.refresh();
  assert.equal(await b.act("alice-1", () => Promise.reject(new Unauthorized())), false);
  assert.equal(lost.length, 2);
  assert.equal(b.stale, "");
  assert.equal(b.error, "");
});

test("a 401 while the sign-out is on its way keeps the sign-in away until that answer settles", async (t) => {
  const { MeSession, APIError, Unauthorized } = await load(t);
  // the cookie jar: the sign-out's answer clears whatever cookie is set then
  let cookie = "alice";
  let slow = later();
  let revoked = false;
  const s = new MeSession({
    session: async () => ({}),
    signOut: () => slow.promise.then(() => (cookie = "")),
    questions: () => (revoked ? Promise.reject(new Unauthorized()) : Promise.resolve([])),
  });
  s.enter({ person: "alice" });
  await settle();
  const lost = s.lost;
  const leaving = s.leave();
  revoked = true;
  // the server revoked the session already: a poll and a page both hear 401
  s.count();
  await settle();
  lost(new Unauthorized());
  assert.equal(s.phase, "in");
  assert.equal(s.leaving, true);
  slow.resolve();
  await leaving;
  assert.equal(s.phase, "out");
  // only now can the next person sign in, and their cookie survives
  cookie = "bob";
  s.enter({ person: "bob" });
  assert.equal(cookie, "bob");

  // a sign-out that fails after such a 401 still ends on the sign-in
  slow = later();
  const again = s.leave();
  s.lost(new Unauthorized());
  assert.equal(s.phase, "in");
  slow.reject(new APIError(500, "store down"));
  await again;
  assert.equal(s.phase, "out");
  assert.equal(s.error, "");
});

test("only the badge count asked for last is shown", async (t) => {
  const { MeSession } = await load(t);
  const pending = [];
  const s = new MeSession({
    session: async () => ({}),
    signOut: async () => {},
    questions: () => {
      const l = later();
      pending.push(l);
      return l.promise;
    },
  });
  s.enter({ person: "alice" });
  // the page starts a count after the shell's, and its answer comes first
  const fromPage = s.onCount();
  fromPage.set(1);
  assert.equal(s.waiting, 1);
  pending[0].resolve([1, 2, 3]);
  await settle();
  assert.equal(s.waiting, 1);
  // two shell counts answering in reverse order
  s.count();
  s.count();
  pending[2].resolve([1, 2]);
  await settle();
  pending[1].resolve([1, 2, 3, 4]);
  await settle();
  assert.equal(s.waiting, 2);
});

test("a refresh started before a later one or before an action ended is dropped when it answers late", async (t) => {
  const { Board, Unauthorized } = await load(t);
  const loads = [];
  const lost = [];
  const shown = [];
  const b = new Board(
    () => {
      const l = later();
      loads.push(l);
      return l.promise;
    },
    (err) => lost.push(err),
    () => ({ kept: (list) => shown.push(list.length), failed: () => {} }),
  );
  // a poll is on its way when the person answers a question
  const poll = b.refresh();
  assert.equal(await b.act("q1", async () => {}), true);
  const after = b.refresh();
  loads[1].resolve([]);
  await after;
  assert.deepEqual(b.list, []);
  assert.deepEqual(shown, [0]);
  // the old poll answers last, still holding the answered question
  loads[0].resolve([{ id: "q1" }]);
  await poll;
  assert.deepEqual(b.list, []);
  assert.deepEqual(shown, [0]);

  // an older refresh's error is dropped too
  const older = b.refresh();
  const newer = b.refresh();
  loads[3].resolve([{ id: "q2" }]);
  await newer;
  loads[2].reject(new Unauthorized());
  await older;
  assert.deepEqual(b.list, [{ id: "q2" }]);
  assert.equal(b.stale, "");
  assert.equal(lost.length, 0);
  assert.deepEqual(shown, [0, 1]);
});

test("a timer poll waits for the refresh on its way, so slow answers still land", async (t) => {
  const { Board } = await load(t);
  const loads = [];
  const b = new Board(
    () => {
      const l = later();
      loads.push(l);
      return l.promise;
    },
    () => {},
  );
  // each answer takes longer than the timer: the ticks in between ask nothing
  const first = b.poll();
  b.poll();
  b.poll();
  assert.equal(loads.length, 1);
  loads[0].resolve([{ id: "q1" }]);
  await first;
  assert.equal(b.loaded, true);
  assert.deepEqual(b.list, [{ id: "q1" }]);
  // the next tick asks again
  const second = b.poll();
  assert.equal(loads.length, 2);
  // a refresh after an answer does not wait, and replaces the poll
  const after = b.refresh();
  assert.equal(loads.length, 3);
  loads[2].resolve([]);
  await after;
  // the superseded poll was let go, and its late answer is dropped
  loads[1].resolve([{ id: "q1" }]);
  await second;
  assert.deepEqual(b.list, []);
  b.poll();
  assert.equal(loads.length, 4);
});

test("an action that no refresh follows does not drop the list on its way", async (t) => {
  const { Board, APIError } = await load(t);
  const loads = [];
  const b = new Board(
    () => {
      const l = later();
      loads.push(l);
      return l.promise;
    },
    () => {},
  );
  // the list is loading when the launch form reads its options
  const first = b.refresh();
  assert.equal(await b.act("options", async () => {}), true);
  loads[0].resolve([{ name: "alice-1" }]);
  await first;
  assert.equal(b.loaded, true);
  assert.deepEqual(b.list, [{ name: "alice-1" }]);
  // a failed action leaves the next load alone too
  const second = b.refresh();
  assert.equal(await b.act("alice-1", () => Promise.reject(new APIError(409, "already running")), "alice-1"), false);
  loads[1].resolve([{ name: "alice-1" }, { name: "alice-2" }]);
  await second;
  assert.equal(b.list.length, 2);
  assert.equal(b.error, "alice-1: already running");
});

test("the badge timer waits for the count on its way", async (t) => {
  const { MeSession } = await load(t);
  const pending = [];
  const s = new MeSession({
    session: async () => ({ person: "alice" }),
    signOut: async () => {},
    questions: () => {
      const l = later();
      pending.push(l);
      return l.promise;
    },
  });
  await s.check();
  assert.equal(pending.length, 1);
  s.poll();
  s.poll();
  assert.equal(pending.length, 1);
  pending[0].resolve([1, 2, 3]);
  await settle();
  assert.equal(s.waiting, 3);
  s.poll();
  assert.equal(pending.length, 2);
  // a count left from the last person does not hold the next one's timer
  await s.leave();
  await s.check();
  assert.equal(pending.length, 3);
  pending[2].resolve([]);
  await settle();
  s.poll();
  assert.equal(pending.length, 4);
  s.dispose();
});

// tracked is a load that records each request with its signal, settled when
// the test says.
function tracked() {
  const reqs = [];
  const load = (signal) => {
    const l = later();
    reqs.push({ ...l, signal });
    return l.promise;
  };
  return { reqs, load };
}

test("answers slower than the timer keep landing, however many ticks each takes", async (t) => {
  const { Board, MeSession } = await load(t);
  const { reqs, load: loadList } = tracked();
  const b = new Board(loadList, () => {});
  for (let n = 1; n <= 5; n++) {
    const p = b.poll();
    // many ticks pass while the answer is out; none asks again or lets it go
    for (let i = 0; i < 10; i++) b.poll();
    assert.equal(reqs.length, n);
    assert.equal(reqs[n - 1].signal.aborted, false);
    reqs[n - 1].resolve(Array.from({ length: n }, (_, k) => ({ id: `q${k}` })));
    await p;
    assert.equal(b.loaded, true);
    assert.equal(b.list.length, n);
  }

  const counts = tracked();
  const s = new MeSession({ session: async () => ({ person: "alice" }), signOut: async () => {}, questions: counts.load });
  await s.check();
  for (let n = 1; n <= 5; n++) {
    if (n > 1) s.poll();
    for (let i = 0; i < 10; i++) s.poll();
    assert.equal(counts.reqs.length, n);
    counts.reqs[n - 1].resolve(Array.from({ length: n }));
    await settle();
    assert.equal(s.waiting, n);
  }
});

test("a read that does not answer is given up at its deadline, says so, and is asked again", async (t) => {
  const { Board, MeSession, TimedOut } = await load(t);
  const deadline = 20;
  const { reqs, load: loadList } = tracked();
  const b = new Board(loadList, () => {}, undefined, deadline);
  const first = b.poll();
  b.poll();
  // the load never settles, but the board lets it go at the deadline
  await first;
  assert.equal(reqs.length, 1);
  assert.equal(reqs[0].signal.aborted, true);
  assert.ok(reqs[0].signal.reason instanceof TimedOut);
  assert.match(b.stale, /did not answer within .* asked again/);
  // the next tick asks again, and its answer clears the warning
  const second = b.poll();
  assert.equal(reqs.length, 2);
  reqs[1].resolve([{ id: "q1" }]);
  await second;
  assert.equal(b.stale, "");
  assert.deepEqual(b.list, [{ id: "q1" }]);

  const counts = tracked();
  const s = new MeSession({ session: async () => ({ person: "alice" }), signOut: async () => {}, questions: counts.load }, deadline);
  await s.check();
  s.poll();
  assert.equal(counts.reqs.length, 1);
  await new Promise((r) => setTimeout(r, deadline * 3));
  assert.equal(counts.reqs[0].signal.aborted, true);
  assert.match(s.countError, /did not answer within/);
  // only one count is ever out: the timer asks again once the last gave up
  s.poll();
  s.poll();
  assert.equal(counts.reqs.length, 2);
  counts.reqs[1].resolve([1]);
  await settle();
  assert.equal(s.waiting, 1);
  assert.equal(s.countError, "");
});

test("a page going away or a new session lets go of the reads on their way", async (t) => {
  const { Board, MeSession } = await load(t);
  const { reqs, load: loadList } = tracked();
  const b = new Board(loadList, () => {});
  const p = b.poll();
  b.dispose();
  await p;
  assert.equal(reqs[0].signal.aborted, true);
  assert.equal(b.stale, "");
  assert.equal(b.loaded, false);

  const counts = tracked();
  const s = new MeSession({ session: async () => ({ person: "alice" }), signOut: async () => {}, questions: counts.load });
  await s.check();
  await s.leave();
  assert.equal(counts.reqs[0].signal.aborted, true);
  await s.check();
  assert.equal(counts.reqs[1].signal.aborted, false);
  s.dispose();
  assert.equal(counts.reqs[1].signal.aborted, true);
  await settle();
  assert.equal(s.countError, "");
});

test("the badge warning follows the count asked for last, the Approvals list's included", async (t) => {
  const { Board, MeSession, APIError } = await load(t);
  const counts = tracked();
  const s = new MeSession({ session: async () => ({ person: "alice" }), signOut: async () => {}, questions: counts.load });
  await s.check();
  // the shell's count fails, then the Approvals page's list arrives
  counts.reqs[0].reject(new APIError(500, "store down"));
  await settle();
  assert.equal(s.countError, "store down");
  const lists = tracked();
  const b = new Board(lists.load, () => {}, () => {
    const c = s.onCount();
    return { kept: (q) => c.set(q.length), failed: c.fail };
  });
  const first = b.refresh();
  lists.reqs[0].resolve([{ id: "q1" }, { id: "q2" }]);
  await first;
  assert.equal(s.waiting, 2);
  assert.equal(s.countError, "");

  // a shell count older than the page's refresh fails late: it is dropped
  s.count();
  const second = b.refresh();
  lists.reqs[1].resolve([{ id: "q1" }]);
  await second;
  counts.reqs[1].reject(new APIError(500, "store down"));
  await settle();
  assert.equal(s.waiting, 1);
  assert.equal(s.countError, "");

  // a list refresh that fails puts the warning on the tab, and keeps the count
  const third = b.refresh();
  lists.reqs[2].reject(new APIError(503, "node busy"));
  await third;
  assert.equal(b.stale, "node busy");
  assert.equal(s.countError, "node busy");
  assert.equal(s.waiting, 1);
});

test("a list read given up at its deadline shows the ? on the tab", async (t) => {
  const { Board, MeSession } = await load(t);
  const s = new MeSession({ session: async () => ({ person: "alice" }), signOut: async () => {}, questions: async () => [] });
  await s.check();
  await settle();
  const lists = tracked();
  const b = new Board(lists.load, () => {}, () => {
    const c = s.onCount();
    return { kept: (q) => c.set(q.length), failed: c.fail };
  }, 20);
  await b.refresh();
  assert.match(s.countError, /did not answer within/);
});

test("a disposed board starts no refresh, even one asked for after an action", async (t) => {
  const { Board } = await load(t);
  const { reqs, load: loadList } = tracked();
  let begun = 0;
  const b = new Board(loadList, () => {}, () => {
    begun++;
    return { kept: () => {}, failed: () => {} };
  });
  const decision = later();
  const acting = b.act("q1", () => decision.promise);
  b.dispose();
  // the decision answers after the page is gone, and the page then refreshes
  decision.resolve();
  assert.equal(await acting, true);
  await b.refresh();
  await b.poll();
  assert.equal(reqs.length, 0);
  assert.equal(begun, 0);
});
