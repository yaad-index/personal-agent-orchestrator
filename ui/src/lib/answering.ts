import type { Binding, ChannelConfig, ChannelDefault } from "./api";

// An agent that answers on a conversation: as its default agent, which a
// message naming no agent goes to, or because a standing binding sends its
// replies there (ADR-0029), or both.
export interface Answerer {
  agent: string;
  isDefault: boolean;
  bound: boolean;
}

// groupKey is where the default agent of a channel's own group, or named topic,
// is stored: "group:<name>", or "" for a private conversation. A topic that is
// not named is its group's.
export function groupKey(c: ChannelConfig): string {
  if (!c.target || c.target === "private") return "";
  const [gid, tid] = c.target.split("/");
  const g = c.groups?.find((x) => x.id === gid);
  if (!g) return "";
  const t = tid ? g.topics?.find((x) => x.id === tid) : undefined;
  return `group:${t ? t.name : g.name}`;
}

// defaultKey is the key whose default agent answers the channel's conversation:
// its group's or topic's own when it has one, and otherwise the channel's.
export function defaultKey(c: ChannelConfig, defaults: Record<string, string>): string {
  const g = groupKey(c);
  return g && defaults[g] ? g : c.name;
}

export const defaultsByKey = (ds: ChannelDefault[]): Record<string, string> => Object.fromEntries(ds.map((d) => [d.channel ?? "", d.agent]));

// answerers is, for each channel by name, the agents that answer on it: its
// default agent first, then each agent whose replies a binding sends there.
export function answerers(chans: ChannelConfig[], bindings: Binding[], defaults: Record<string, string>): Record<string, Answerer[]> {
  const out: Record<string, Answerer[]> = {};
  for (const c of chans) {
    const list: Answerer[] = [];
    const d = defaults[defaultKey(c, defaults)];
    if (d) list.push({ agent: d, isDefault: true, bound: false });
    for (const b of bindings) {
      if (!b.channels?.includes(c.name)) continue;
      const had = list.find((a) => a.agent === b.agent);
      if (had) had.bound = true;
      else list.push({ agent: b.agent, isDefault: false, bound: true });
    }
    out[c.name] = list;
  }
  return out;
}

// answersOn turns answerers around: for each agent, the channels it answers on.
export function answersOn(by: Record<string, Answerer[]>): Record<string, { channel: string; isDefault: boolean; bound: boolean }[]> {
  const out: Record<string, { channel: string; isDefault: boolean; bound: boolean }[]> = {};
  for (const [channel, list] of Object.entries(by)) {
    for (const a of list) (out[a.agent] ??= []).push({ channel, isDefault: a.isDefault, bound: a.bound });
  }
  return out;
}

// how says in words why an agent answers on a channel.
export const how = (a: { isDefault: boolean; bound: boolean }) =>
  a.isDefault && a.bound ? "its default agent, and its replies are bound here" : a.isDefault ? "its default agent: a message naming no agent goes to it" : "its replies are bound here (output routing)";
