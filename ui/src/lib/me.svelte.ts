// The user UI's state (ADR-0162), apart from its markup so it can be tested
// without a browser: the signed-in session, and a page's list with its
// refresh and its actions.
import { session, signOut, questions, APIError, Unauthorized, type Session } from "./userApi";

export const unanswered = "The node did not answer.";

// readDeadline is how long a list or badge read may take before the page
// gives up on it and says so. The timers ask again only once a read has
// settled, so this bounds both how long they wait and how many reads are out.
export const readDeadline = 60_000;

// TimedOut is a read given up on at its deadline.
export class TimedOut extends Error {
  constructor(ms: number) {
    super(`The node did not answer within ${Math.round(ms / 1000)} seconds. It is asked again on the next refresh.`);
  }
}

// Released is a read the page let go: superseded, or its page or session gone.
// Nothing shows it.
class Released extends Error {}

// reason is the node's refusal, or the fallback when there was no answer.
export const reason = (err: unknown, fallback = unanswered) =>
  err instanceof APIError || err instanceof TimedOut ? err.message : fallback;

// Count takes one badge count's answer: how many questions are waiting, or
// why the count failed.
export interface Count {
  set: (n: number) => void;
  fail: (err: unknown) => void;
}

interface Read<T> {
  done: Promise<T>;
  release: () => void;
}

// deadlined starts read with a signal that aborts at the deadline (TimedOut)
// or on release (Released). done settles by then even if read ignores the
// signal, so a stalled connection never keeps a read open past its deadline.
function deadlined<T>(read: (signal: AbortSignal) => Promise<T>, ms: number): Read<T> {
  const c = new AbortController();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const gaveUp = new Promise<never>((_, reject) => {
    c.signal.addEventListener("abort", () => reject(c.signal.reason), { once: true });
    timer = setTimeout(() => c.abort(new TimedOut(ms)), ms);
  });
  const done = Promise.race([new Promise<T>((resolve) => resolve(read(c.signal))), gaveUp]).finally(() => clearTimeout(timer));
  return { done, release: () => c.abort(new Released()) };
}

// codeRefused says why a sign-in failed. The node answers 401 for a code that
// is wrong, used or expired, and does not say which.
export function codeRefused(err: unknown): string {
  if (err instanceof Unauthorized) return "That code did not work. It may be mistyped, used or expired: ask for a new one.";
  return reason(err);
}

export interface SessionAPI {
  session: () => Promise<Session>;
  signOut: () => Promise<void>;
  questions: (signal?: AbortSignal) => Promise<unknown[]>;
}

// MeSession is the page's sign-in state. Each sign-in and sign-out starts a new
// generation, and a callback made for one generation does nothing in another:
// a slow answer meant for the last person never shows them to the next one or
// signs the next one out.
export class MeSession {
  // checking: asking whether the cookie is still good; unavailable: the node
  // did not answer that; out: the sign-in; in: the pages.
  phase: "checking" | "unavailable" | "out" | "in" = $state("checking");
  me: Session | null = $state(null);
  // the questions waiting for the person signed in
  waiting = $state(0);
  // why the last sign-out or session check failed
  error = $state("");
  // why the badge count asked for last failed; the badge may be out of date
  countError = $state("");
  leaving = $state(false);
  #generation = 0;
  // the last badge count asked for; only its answer is shown
  #counts = 0;
  // the shell's count on its way, in this generation
  #counting: Read<unknown[]> | null = null;
  #deadline: number;
  // a 401 came while a sign-out was on its way
  #lostLeaving = false;
  #api: SessionAPI;

  constructor(api: SessionAPI = { session, signOut, questions }, deadline = readDeadline) {
    this.#api = api;
    this.#deadline = deadline;
  }

  // bind returns f for this generation: called after the next sign-in or
  // sign-out, it does nothing.
  bind<A extends unknown[]>(f: (...args: A) => void): (...args: A) => void {
    const g = this.#generation;
    return (...args: A) => {
      if (g === this.#generation) f(...args);
    };
  }

  #next(phase: "out" | "in", me: Session | null) {
    this.#generation++;
    this.me = me;
    this.phase = phase;
    this.waiting = 0;
    this.error = "";
    this.countError = "";
    this.#release();
  }

  #release() {
    this.#counting?.release();
    this.#counting = null;
  }

  // dispose lets go of the count on its way, for a page going away.
  dispose() {
    this.#generation++;
    this.#release();
  }

  // check asks whether the cookie still holds a session. Only a 401 sends the
  // page to the sign-in; no answer says so and offers to ask again.
  async check() {
    this.phase = "checking";
    this.error = "";
    const done = this.bind((f: () => void) => f());
    try {
      const s = await this.#api.session();
      done(() => this.enter(s));
    } catch (err) {
      done(() => {
        if (err instanceof Unauthorized) {
          this.#next("out", null);
        } else {
          this.phase = "unavailable";
          this.error = reason(err);
        }
      });
    }
  }

  enter(s: Session) {
    this.#next("in", s);
    this.count();
  }

  // count reads the number of questions waiting, for the tab's badge.
  // A count replaces the shell's count still on its way.
  count() {
    const c = this.onCount();
    const mine = this.bind((f: () => void) => f());
    this.#release();
    const read = deadlined((signal) => this.#api.questions(signal), this.#deadline);
    this.#counting = read;
    read.done
      .then((q) => c.set(q.length))
      .catch((err) => {
        if (err instanceof Unauthorized) mine(() => this.lost(err));
        else if (!(err instanceof Released)) c.fail(err);
      })
      .finally(() => {
        if (this.#counting === read) this.#counting = null;
      });
  }

  // poll is count for the timer: it asks only when no count is on its way,
  // so an answer slower than the timer still lands. A count settles by its
  // deadline, so the timer waits at most that long, and only one is out.
  poll() {
    if (this.#counting) return;
    this.count();
  }

  // lost, for this generation, sends a page whose session ended back to the
  // sign-in. Read it where a page is made, so the page gets that generation's.
  // While a sign-out is on its way the sign-in waits for its answer: that
  // answer clears the session cookie, and would clear the next person's.
  get lost(): (err: unknown) => void {
    return this.bind((err: unknown) => {
      if (!(err instanceof Unauthorized)) return;
      if (this.leaving) this.#lostLeaving = true;
      else this.#next("out", null);
    });
  }

  // onCount, for this generation, starts a badge count: call it when asking
  // for the list, and give what it returns the answer or the failure. Only
  // the count asked for last is shown, its failure included: a slow answer or
  // error never replaces a newer one, and a count that works clears the
  // warning, whether the shell or the Approvals page asked.
  get onCount(): () => Count {
    const g = this.#generation;
    const none: Count = { set: () => {}, fail: () => {} };
    return () => {
      if (g !== this.#generation) return none;
      const t = ++this.#counts;
      const last = () => g === this.#generation && t === this.#counts;
      return {
        set: (n) => {
          if (!last()) return;
          this.waiting = n;
          this.countError = "";
        },
        fail: (err) => {
          if (last()) this.countError = reason(err);
        },
      };
    };
  }

  // leave signs out. The page shows the sign-in only once the node confirms
  // the session is over (a 401 says it already was); otherwise the cookie may
  // still be good, so it says the sign-out failed and stays.
  async leave() {
    if (this.leaving) return;
    this.leaving = true;
    this.#lostLeaving = false;
    this.error = "";
    const done = this.bind((f: () => void) => f());
    try {
      await this.#api.signOut();
      done(() => this.#next("out", null));
    } catch (err) {
      // a 401, to this or to a request while it was on its way: the session is over
      done(() => {
        if (err instanceof Unauthorized || this.#lostLeaving) this.#next("out", null);
        else this.error = `Not signed out: ${reason(err)}`;
      });
    } finally {
      this.leaving = false;
      this.#lostLeaving = false;
    }
  }
}

// Outcome hears how a kept refresh ended.
export interface Outcome<T> {
  kept: (list: T[]) => void;
  failed: (err: unknown) => void;
}

// Board is a page's list: loaded on mount and on a timer, with the actions
// taken on it. A failed refresh says so until the next one works; a failed
// action keeps its reason through later refreshes. Each action runs under its
// own key, and a key already running does not start again. Only the refresh
// started last counts: an older one's answer or error, arriving late, is
// dropped, and its request let go. The page refreshes after an action whose
// answer changes the list, and that refresh replaces any poll started before
// it. A timer poll never replaces a refresh: it waits for it. Each read gives
// up at its deadline and says so. dispose lets go of the one on its way and
// ends the board: no refresh starts after it.
export class Board<T> {
  list: T[] = $state([]);
  loaded = $state(false);
  // the last refresh failed
  stale = $state("");
  // the last action failed
  error = $state("");
  pending: Record<string, boolean> = $state({});
  #load: (signal: AbortSignal) => Promise<T[]>;
  #lost: (err: unknown) => void;
  #begin?: () => Outcome<T>;
  // bumped by each refresh; a refresh whose number is no longer current is
  // superseded
  #round = 0;
  // the current refresh's read, while it is on its way
  #reading: Read<T[]> | null = null;
  #deadline: number;
  #disposed = false;

  // begin, if given, is called as each refresh starts; what it returns hears
  // how that refresh ended, only if it was not superseded: the list, or why it
  // failed (a 401 goes to lost instead).
  constructor(
    load: (signal: AbortSignal) => Promise<T[]>,
    lost: (err: unknown) => void,
    begin?: () => Outcome<T>,
    deadline = readDeadline,
  ) {
    this.#load = load;
    this.#lost = lost;
    this.#begin = begin;
    this.#deadline = deadline;
  }

  busy(key: string): boolean {
    return this.pending[key] === true;
  }

  get idle(): boolean {
    return Object.keys(this.pending).length === 0;
  }

  // poll is refresh for a timer: it does nothing while a refresh is on its
  // way, so an answer slower than the timer still lands. A refresh settles by
  // its deadline, so the timer waits at most that long.
  async poll() {
    if (this.#reading) return;
    await this.refresh();
  }

  // dispose lets go of the refresh on its way, for a page going away; its
  // answer is dropped. The board is done: a refresh asked for later, such as
  // the one after an action that ends once the page is gone, does nothing.
  dispose() {
    this.#disposed = true;
    this.#round++;
    this.#reading?.release();
    this.#reading = null;
  }

  async refresh() {
    if (this.#disposed) return;
    const round = ++this.#round;
    // the refresh this one replaces: its answer would be dropped anyway
    this.#reading?.release();
    const publish = this.#begin?.();
    const read = deadlined(this.#load, this.#deadline);
    this.#reading = read;
    try {
      const list = await read.done;
      if (round !== this.#round) return;
      this.list = list;
      this.loaded = true;
      this.stale = "";
      publish?.kept(list);
    } catch (err) {
      if (round !== this.#round) return;
      if (err instanceof Unauthorized) this.#lost(err);
      else {
        this.stale = reason(err);
        publish?.failed(err);
      }
    } finally {
      if (this.#reading === read) this.#reading = null;
    }
  }

  // act runs f under key, and reports whether it worked. It does nothing
  // while key is still running.
  async act(key: string, f: () => Promise<unknown>, label = ""): Promise<boolean> {
    if (this.busy(key)) return false;
    this.pending[key] = true;
    this.error = "";
    try {
      await f();
      return true;
    } catch (err) {
      if (err instanceof Unauthorized) this.#lost(err);
      else this.error = label ? `${label}: ${reason(err)}` : reason(err);
      return false;
    } finally {
      delete this.pending[key];
    }
  }
}
