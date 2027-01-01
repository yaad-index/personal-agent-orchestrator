import type { Left } from "./api";

export const reasons = {
  "kept-harvest-incomplete": "harvest failed or incomplete",
  "kept-removal-failed": "removal failed",
  "not-verified": "could not be verified as the current session",
  "no-record": "no record",
};

export function leftGroups(left: Left[]) {
  const kept = (l: Left) => l.reason?.startsWith("kept-");
  return [
    { title: "Kept working directories", kept: true, rows: left.filter(kept) },
    { title: "Left by a restart", kept: false, rows: left.filter(l => !kept(l)) },
  ].filter(group => group.rows.length);
}
