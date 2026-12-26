// How the Harvests page orders the store: by profile, and within a profile as a
// tree of what each harvest was made on top of.

import type { Harvest } from "./api";

// Node is a harvest in the tree, with the harvests made on top of it.
export interface Node {
  h: Harvest;
  depth: number;
  // parentGone says it names a seed the list does not hold: deleted, or of
  // another launchProfile
  parentGone: boolean;
}

// LaunchProfileGroup is the harvests of agents spawned from one launchProfile, as a tree
// flattened in reading order.
export interface LaunchProfileGroup {
  launchProfile: string;
  rows: Node[];
  bytes: number;
}

const newestFirst = (a: Harvest, b: Harvest) => b.time.localeCompare(a.time) || a.id.localeCompare(b.id);

// byLaunchProfile groups the harvests by profile, the harvests of no known launchProfile
// last, and orders each group as a tree: a harvest under the one it was made
// on top of, newest first at each level. With flat, each group is a plain
// list, newest first.
export function byLaunchProfile(list: Harvest[], flat = false): LaunchProfileGroup[] {
  const groups = new Map<string, Harvest[]>();
  for (const h of list) {
    const r = h.profile ?? "";
    groups.set(r, [...(groups.get(r) ?? []), h]);
  }
  const out: LaunchProfileGroup[] = [];
  for (const [launchProfile, hs] of groups) {
    const ids = new Set(hs.map((h) => h.id));
    const children = new Map<string, Harvest[]>();
    const roots: Harvest[] = [];
    for (const h of hs) {
      if (!flat && h.seed && ids.has(h.seed) && h.seed !== h.id) children.set(h.seed, [...(children.get(h.seed) ?? []), h]);
      else roots.push(h);
    }
    const rows: Node[] = [];
    const seen = new Set<string>();
    const walk = (h: Harvest, depth: number) => {
      if (seen.has(h.id)) return;
      seen.add(h.id);
      rows.push({ h, depth, parentGone: !!h.seed && (flat ? false : !ids.has(h.seed)) });
      for (const c of (children.get(h.id) ?? []).sort(newestFirst)) walk(c, depth + 1);
    };
    for (const h of roots.sort(newestFirst)) walk(h, 0);
    // a cycle no seed can make leaves a harvest unreached; it is listed all the same
    for (const h of hs.sort(newestFirst)) walk(h, 0);
    out.push({ launchProfile, rows, bytes: hs.reduce((n, h) => n + h.bytes, 0) });
  }
  return out.sort((a, b) => Number(!a.launchProfile) - Number(!b.launchProfile) || a.launchProfile.localeCompare(b.launchProfile));
}

// curated reports whether the operator added or deleted a file since the run.
export const curated = (h: Harvest) => (h.changes ?? []).some((c) => c.op !== "label");

// origin says what a harvest's working directory was made from, in words.
export function origin(h: Harvest): string {
  if (h.seed) return "made on top of " + h.seed;
  if (h.fresh) return "made fresh";
  return "seed not recorded";
}

// name is how a harvest reads: the operator's label, or its agent.
export const name = (h: Harvest) => h.label || h.agent;
