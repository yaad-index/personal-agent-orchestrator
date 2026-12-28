# Updating pao itself

A node can update its own build to a newer published release. The node does it itself, in the `pao run` process. No agent is involved and nothing runs inside an agent's confinement, which could not replace the running binary anyway.

## Install from the UI

The **Node** page shows the running release tag under **Build**. For development builds it shows the short commit with a `-dirty` suffix if the source tree had changes, or `unknown` if no commit was recorded.

Open **Advanced → Node updates** to see the running release tag. Choose **Check for update** to query the latest published release, even when automatic updates are off. A development build can check for releases but cannot install them.

If the release is newer, choose **Install** and confirm the tag. The node checks that the release is still current, then verifies and stages it just as it would on a scheduled check. If another release has appeared, check again before installing. After the restart, sign in again to verify the running version.

An explicit install can retry a failed release or move past the automatic pin. It leaves the schedule and configured pin unchanged. An older pin will never downgrade the node.

## Automatic updates

Automatic updates are **off by default**. Turn them on in the orchestrator configuration:

```yaml
self_update:
  auto: true        # look for newer releases and install them
  every: 6h         # how often to look (default 6h, at least 5m)
  pin: pao-v0.35.0  # optional: the one release to run
```

- **`auto`** turns the automatic update on. Without it the node skips scheduled checks.
- **`every`** is how often the node looks for a newer release. It first looks ten minutes after it starts serving.
- **`pin`**, when set, selects the release for automatic updates. The schedule updates to the pin when it is newer than the running build and never goes past it. A pin older than the running build holds the node where it is: it never moves back. Leave `pin` out to follow the latest release.

`self_update` is read when pao starts. A change to it takes a restart; `pao reload` refuses it.

Only a release build updates itself. A build you made yourself (`go build`, `make build` outside a release) reports its version as something other than a release tag, logs that the self-update is off, and never updates.

## What happens

1. **Look.** The node reads the latest release's tag from the release page (no API token is needed), or takes the pin. A release no newer than the running build is left alone.
2. **Download and verify, while the node keeps serving.** The node downloads the release's `SHA256SUMS` and the binary for its platform (`linux_amd64` or `linux_arm64`) into `<binary>.update/` beside its own binary, and checks the binary against its checksum.
3. **Check the configuration with the new build, before anything is swapped.** The node runs the new build's `pao config check` on its configuration file. A configuration the new build would not start with stops the update here.
4. **Swap and restart.** Only then does the node stop, as for a restart: agents keep running (see [what a restart keeps](running.md#what-a-restart-keeps-and-what-it-doesnt)). The previous binary is kept, the new one renamed over it, and the new build started.
5. **Wait for it to serve.** The new build has two minutes to open its listeners and say it serves. Until it does, the previous build is kept.
6. **Roll back if it does not.** A new build that stops before it serves, or does not say it serves in time, is stopped. The previous binary is put back and started instead, and the node stays up on it.

The downtime is the stop and the new build's start. The download and the configuration check happen while the old build serves.

## How you hear about it

The build that serves afterwards tells the operator once, in the log and as a message from pao:

- `pao updated itself from pao-v0.34.1 to pao-v0.35.0.`
- or that it did not, why, and that it runs the previous release and will not try that release again automatically.

A release that failed its checksum, the configuration check or its start is never tried again automatically. A newer release is. Setting `pin` to a release that already failed tries it once more; if it fails again, it is not tried again under that pin. A pin that was already set when its release failed does not retry it, after a restart either. Change the pin and set it back to try once more. A stop of the node while it stages a release does not count as a failure. The node keeps this in `self-update.json` in its state directory: remove the file to let it try a failed release again.

## Under a service manager

The process the service manager started stays its main process. On its first update it stays up as the supervisor of the build that serves, passes SIGINT and SIGTERM on to it and exits with its status. This is the same supervisor an agent's update runs under. Every later update is staged by the serving build and installed by the same supervisor, so supervisors never pile up. The build that serves after an install, the new one or the one put back, tells the supervisor where it records (in its state directory) as it says it serves, and the supervisor records the outcome there, under the pin the release was staged with. So a `state_dir` change, made before the release was staged or applied by the update's own restart, does not hide a rollback from the build that serves. When no build says one, the outcome goes to the state directory of the build that staged the release. A restart from the management UI restarts the serving build under the supervisor.

A supervisor from a release before this feature (one an agent's update to `pao-v0.35.0` left in place, say) installs only an agent's update, not a release the node staged. Each supervisor says, as it starts a build, whether it installs a staged release. A build serving under one that does not say so does not look for releases. It logs and tells the operator once per start to restart the pao service. After that restart the node supervises itself with its current build, and updates itself from then on.

If neither the new build nor the previous one starts, the supervisor exits with a failure, and a service manager with `Restart=on-failure` (as in [running.md](running.md#systemd)) starts the node again. If the supervisor is killed while a new build is on trial, the next `pao run` puts the previous binary back before it starts, and reports the update as rolled back.

The binary must be writable by the node user, and the directory it is in too: the update stages its files beside the binary and swaps it by renaming. Beside the binary it uses `<binary>.update.lock` (held while a release is staged, so only one stage runs at a time), `<binary>.update-working/` (where a release is built, with an `owner` mark) and `<binary>.update/` (the staged release). The `owner` mark moves with the release into `<binary>.update/`. A stage left unfinished by a stop is cleared on the next one, and an install left unfinished is undone at the next start. Both happen only to a directory that carries the mark and names a release. Anything else at those paths, such as a `<binary>.update/` without the mark, is not renamed or removed. It stops the update until you move it away. A binary only root may replace cannot update itself.

## Agents and updates

No agent can start, stop or steer a self-update. An agent can ask for an update through the node-admin tool `update_node` ([tags.md](tags.md)), which goes through the gate. It is installed by the same supervisor and kept the same way until the new build serves. When an agent's update is waiting, it goes first: a release the node staged of itself is dropped, and the node looks again on its schedule.
