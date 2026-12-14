// An agent's permission modes (ADR-0094), as the UI offers them.
export const modes = ["ask", "auto", "plan"] as const;

// what each mode does with an action nothing else allows
export const modeAbout: Record<string, string> = {
  ask: "asks you",
  auto: "lets it run, except what auto mode still asks about",
  plan: "lets only reads run",
};

// modeNote says where the mode in effect comes from when it is not the
// agent's own: the tags it is taken from. Empty when it is the agent's own.
export function modeNote(mode: string | undefined, from: string[] | undefined): string {
  if (!from?.length) return "";
  return `in effect ${mode ?? "ask"}, from ${from.length === 1 ? "tag" : "tags"} ${from.join(", ")}`;
}

// unconfinedNote is what an agent in auto mode whose session was not started
// confined is shown: it is asked as in ask mode until it is.
export const unconfinedNote = "not started confined, so it asks until it is";

// autoWarning is what the operator confirms before putting an agent in auto.
export const autoWarning = (name: string) =>
  `Put ${name} in auto mode? It then runs what nothing else allows without asking you. It is still asked about reaching another host, sudo, pao's own places, and lines pao can't read. It runs confined, seeing none of pao's home but what it needs, from its next start; until then it asks.`;
