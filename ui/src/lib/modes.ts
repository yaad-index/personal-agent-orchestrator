// An agent's permission modes (ADR-0094), as the UI offers them.
export const modes = ["ask", "auto", "skip", "plan"] as const;

// what each mode does with an action nothing else allows
export const modeAbout: Record<string, string> = {
  ask: "asks you",
  auto: "lets it run, except the node's deny-list",
  skip: "lets it all run",
  plan: "lets only reads run",
};

// modeNote says where the mode in effect comes from when it is not the
// agent's own: the tags it is taken from. Empty when it is the agent's own.
export function modeNote(mode: string | undefined, from: string[] | undefined): string {
  if (!from?.length) return "";
  return `in effect ${mode ?? "ask"}, from ${from.length === 1 ? "tag" : "tags"} ${from.join(", ")}`;
}

// unconfinedNote is what an agent in auto or skip mode whose session was not started
// confined is shown: it is asked as in ask mode until it is.
export const unconfinedNote = "not started confined, so it asks until it is";

// loosens reports whether mode is one only the operator confers, confirmed
// first: auto or skip (ADR-0104).
export const loosens = (mode: string) => mode === "auto" || mode === "skip";

// looseWarning is what the operator confirms before putting an agent in auto
// or skip mode.
export const looseWarning = (name: string, mode: string) =>
  `Put ${name} in ${mode} mode? It then runs what nothing else allows without asking you${
    mode === "auto" ? ", but for the programs that destroy a disk or a host, which it is refused" : ""
  }. It never runs sudo here. It runs confined, seeing none of pao's home but what it needs, from its next start; until then it asks.`;
