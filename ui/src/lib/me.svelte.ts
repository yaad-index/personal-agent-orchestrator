// The user UI's state (ADR-0162), apart from its markup so it can be tested
// without a browser: the signed-in session, and a page's list with its
// refresh and its actions.
import { session, signOut, questions, APIError, Unauthorized, type Session } from "./userApi";

export const unanswered = "The node did not answer.";

// reason is the node's refusal, or the fallback when there was no answer.
export const reason = (err: unknown, fallback = unanswered) => (err instanceof APIError ? err.message : fallback);

// codeRefused says why a sign-in failed. The node answers 401 for a code that
// is wrong, used or expired, and does not say which.
export function codeRefused(err: unknown): string {
  if (err instanceof Unauthorized) return "That code did not work. It may be mistyped, used or expired: ask for a new one.";
  return reason(err);
}

export interface SessionAPI {
  session: () => Promise<Session>;
  signOut: () => Promise<void>;
  questions: () => Promise<unknown[]>;
}

// pollPatience is how many timer ticks a poll waits for a request on its way
// before it asks again anyway. The fetches carry no timeout, so a request
// stalled on the connection would otherwise stop the timer for good.
export const pollPatience = 4;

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
  leaving = $state(false);
  #generation = 0;
  // the last badge count asked for; only its answer is shown
  #counts = 0;
  // the shell's counts still on their way, in this generation
  #counting = 0;
  // timer ticks skipped since the last count started
  #skipped = 0;
  // a 401 came while a sign-out was on its way
  #lostLeaving = false;
  #api: SessionAPI;

  constructor(api: SessionAPI = { session, signOut, questions }) {
    this.#api = api;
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
    this.#counting = 0;
    this.#skipped = 0;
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
  count() {
    const set = this.onCount();
    const lost = this.lost;
    const g = this.#generation;
    this.#counting++;
    this.#skipped = 0;
    this.#api
      .questions()
      .then((q) => set(q.length))
      .catch(lost)
      .finally(() => {
        if (g === this.#generation) this.#counting--;
      });
  }

  // poll is count for the timer: it asks only when no count is on its way,
  // so answers slower than the timer still land instead of each being
  // replaced by the next before it arrives. A count that never answers
  // holds the timer for at most pollPatience ticks, then a new one starts.
  poll() {
    if (this.#counting > 0 && ++this.#skipped < pollPatience) return;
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
  // for the list, and call what it returns with the answer. Only the count
  // asked for last is shown, so a slow answer never replaces a newer one.
  get onCount(): () => (n: number) => void {
    const g = this.#generation;
    return () => {
      if (g !== this.#generation) return () => {};
      const t = ++this.#counts;
      return (n: number) => {
        if (g === this.#generation && t === this.#counts) this.waiting = n;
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

// Board is a page's list: loaded on mount and on a timer, with the actions
// taken on it. A failed refresh says so until the next one works; a failed
// action keeps its reason through later refreshes. Each action runs under its
// own key, and a key already running does not start again. Only the refresh
// started last counts: an older one's answer or error, arriving late, is
// dropped. The page refreshes after an action whose answer changes the list,
// and that refresh replaces any poll started before it.
export class Board<T> {
  list: T[] = $state([]);
  loaded = $state(false);
  // the last refresh failed
  stale = $state("");
  // the last action failed
  error = $state("");
  pending: Record<string, boolean> = $state({});
  #load: () => Promise<T[]>;
  #lost: (err: unknown) => void;
  #begin?: () => (list: T[]) => void;
  // bumped by each refresh; a refresh whose number is no longer current is
  // superseded
  #round = 0;
  // refreshes still on their way, current or superseded
  #loading = 0;
  // timer ticks skipped since the last refresh started
  #skipped = 0;

  // begin, if given, is called as each refresh starts; what it returns gets
  // the list only if that refresh's answer is kept.
  constructor(load: () => Promise<T[]>, lost: (err: unknown) => void, begin?: () => (list: T[]) => void) {
    this.#load = load;
    this.#lost = lost;
    this.#begin = begin;
  }

  busy(key: string): boolean {
    return this.pending[key] === true;
  }

  get idle(): boolean {
    return Object.keys(this.pending).length === 0;
  }

  // poll is refresh for a timer: it does nothing while a refresh is on its
  // way, so answers slower than the timer still land instead of each being
  // replaced by the next before it arrives. A refresh that never answers
  // holds the timer for at most pollPatience ticks, then a new one replaces
  // it.
  async poll() {
    if (this.#loading > 0 && ++this.#skipped < pollPatience) return;
    await this.refresh();
  }

  async refresh() {
    const round = ++this.#round;
    this.#skipped = 0;
    const publish = this.#begin?.();
    this.#loading++;
    try {
      const list = await this.#load();
      if (round !== this.#round) return;
      this.list = list;
      this.loaded = true;
      this.stale = "";
      publish?.(list);
    } catch (err) {
      if (round !== this.#round) return;
      if (err instanceof Unauthorized) this.#lost(err);
      else this.stale = reason(err);
    } finally {
      this.#loading--;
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
