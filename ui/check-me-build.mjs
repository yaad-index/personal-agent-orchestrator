// CI already checks the embedded admin build. Check the separate user
// output here so the same build command catches stale assets in either app.
import { execFileSync } from "node:child_process";

if (process.env.GITHUB_ACTIONS === "true") {
  const changes = execFileSync("git", ["status", "--porcelain", "--", "../internal/webui/me-dist"], { encoding: "utf8" });
  if (changes) {
    console.error("Run npm run build and commit the updated /me assets.\n" + changes);
    process.exitCode = 1;
  }
}
