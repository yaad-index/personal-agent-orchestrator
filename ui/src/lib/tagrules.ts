import type { Bundle, Fence, TagGroup } from "./api";
import { action, denyText } from "./capabilities";

// TagRules are what holds back what a tag gives: the node's deny and ask rules
// on its tools, the commands its exec block refuses, and the tag's own danger
// groups (ADR-0114).
export interface TagRules {
  fences: Fence[];
  refused: string[];
  groups: TagGroup[];
  deny: boolean;
  ask: boolean;
}

export function tagRules(b: Bundle | undefined, fences: Fence[]): TagRules {
  const tools = new Set((b?.tools ?? []).map(action));
  if (b?.exec) tools.add(action("exec"));
  // every node rule on a tool it gives
  const mine = fences.filter((f) => tools.has(f.tool));
  const refused = (b?.exec?.deny ?? []).map(denyText);
  // a yellow or red group asks; a tag never refuses outright
  const groups = (b?.groups ?? []).filter((g) => g.level !== "green");
  return {
    fences: mine,
    refused,
    groups: b?.groups ?? [],
    deny: refused.length > 0 || mine.some((f) => f.effect === "deny"),
    ask: mine.some((f) => f.effect === "ask") || groups.length > 0,
  };
}
