// The user UI's API (ADR-0162), on the user listener under /me/api. Every call
// acts for the person signed in, and the node decides what they reach: this
// page only shows what it is given.
import { client } from "./client";

export { APIError, Unauthorized } from "./client";

export const base = "/me/api";
export const call = client(base);

export interface Session {
  person: string;
}

export interface MyAgent {
  name: string;
  tags: string[];
  state: string;
  // the agent's permission mode where it is not the default, ask
  mode?: string;
}

export interface LaunchProfile {
  name: string;
  description: string;
  backend: string;
  model?: string;
}

export interface HeldTag {
  name: string;
  registered: boolean;
  carried: boolean;
}

export interface LaunchOptions {
  profiles: LaunchProfile[];
  tags: HeldTag[];
  // the channels of theirs an agent can be launched onto
  channels: string[];
}

export interface Conversation {
  name: string;
  provider: string;
  target?: string;
  applied: boolean;
}

export interface TaskLogEntry {
  at: string;
  by: string;
  kind: string;
  text?: string;
  status?: string;
}

export interface MyTask {
  id: string;
  title: string;
  description: string;
  done: string;
  tags: string[];
  status: string;
  assignee?: string;
  created: string;
  updated: string;
  log?: TaskLogEntry[];
}

export interface Question {
  id: string;
  agent: string;
  tool: string;
  text: string;
  asked: string;
  binaries?: string[];
}

export type Decision = "allow" | "always" | "deny";
export type AgentAction = "start" | "stop" | "restart";

// Sign-in: ask for a code sent to the person's private chat, then enter it.
export const askCode = (name: string) => call<{ status: string }>("POST", "/code", { name });
export const signIn = (name: string, code: string) => call<Session>("POST", "/signin", { name, code });
export const signOut = () => call<void>("POST", "/signout");
export const session = () => call<Session>("GET", "/session");

// The lists take a signal, so a page can give up on a read that does not answer.
export const agents = (signal?: AbortSignal) => call<MyAgent[]>("GET", "/agents", undefined, signal);
export const launch = (profile: string, channel: string, name = "", tags: string[] = []) =>
  call<{ name: string }>("POST", "/agents", { profile, channel, name, tags });
export const agentAction = (name: string, action: AgentAction) =>
  call<void>("POST", `/agents/${encodeURIComponent(name)}/${action}`);
export const watchURL = (name: string) => `${base}/agents/${encodeURIComponent(name)}/watch`;
export const launchOptions = () => call<LaunchOptions>("GET", "/launch");
export const conversations = (signal?: AbortSignal) => call<Conversation[]>("GET", "/conversations", undefined, signal);
export const tasks = (signal?: AbortSignal) => call<MyTask[]>("GET", "/tasks", undefined, signal);
export const task = (id: string) => call<MyTask>("GET", `/tasks/${encodeURIComponent(id)}`);
export const questions = (signal?: AbortSignal) => call<Question[]>("GET", "/questions", undefined, signal);
export const answer = (id: string, decision: Decision, reason = "", scope = "") =>
  call<void>("POST", `/questions/${encodeURIComponent(id)}`, { decision, reason, scope });
