# Changelog

## Unreleased

- Every launch from a profile now also carries a tag of the profile's name, so the tag set of an agent and of its harvest manifest includes it. A task can ask for that tag to select the profile's model.
- A writable memory tag now enables native memory automatically for configured Codex agents. Without such a tag, private memory still requires `--enable memories`. Enabling it retains earlier sessions for extraction and may incur extra model charges. See [Native memory](docs/codex.md#native-memory).

## [0.53.1](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.53.0...pao-v0.53.1) (2027-01-02)


### Bug Fixes

* **daemon:** use confined tag mounts for file operations ([#1171](https://github.com/yaad-index/personal-agent-orchestrator/issues/1171)) ([0bfbd74](https://github.com/yaad-index/personal-agent-orchestrator/commit/0bfbd74b917574291f91ab1eb0e67976c85b72f9))

## [0.53.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.52.0...pao-v0.53.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* **ui:** allow public user origins and restrict client headers to trusted proxies ([#1167](https://github.com/yaad-index/personal-agent-orchestrator/issues/1167))

### Features

* **ui:** allow public user origins and restrict client headers to trusted proxies ([#1167](https://github.com/yaad-index/personal-agent-orchestrator/issues/1167)) ([d7b7a0f](https://github.com/yaad-index/personal-agent-orchestrator/commit/d7b7a0f86466d0b7730a4570240fc7129a1b85b0))

## [0.52.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.51.0...pao-v0.52.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* **ssh:** ssh.key is removed, with no default key and no upgrade step. A config with ssh.key, or a tag ssh host with no key (the old bare address form included), is refused at load. Rewrite ssh.key as a named key under ssh.keys and give every tag ssh host {host, key}.

### Features

* **ssh:** many named ssh keys, chosen per host by the tag (ADR-0163) ([#1166](https://github.com/yaad-index/personal-agent-orchestrator/issues/1166)) ([7a279cc](https://github.com/yaad-index/personal-agent-orchestrator/commit/7a279cca810e5d59a0a7087a52536ede3c5ed498))

## [0.51.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.50.0...pao-v0.51.0) (2027-01-02)


### Features

* **agents:** show why a workdir was kept on Agents and in one-off task logs ([#1159](https://github.com/yaad-index/personal-agent-orchestrator/issues/1159)) ([14ab533](https://github.com/yaad-index/personal-agent-orchestrator/commit/14ab5337f8a7ad300243d705591ff007e47addf9))
* **chatapi:** the chat command as a third thin surface, user aware ([#1152](https://github.com/yaad-index/personal-agent-orchestrator/issues/1152)) ([25275ad](https://github.com/yaad-index/personal-agent-orchestrator/commit/25275ad60d9e601957834e5c2dc4d93737074d3b))
* **egress:** a confined agent's temp folder is its /tmp, /dev/shm its own ([#1161](https://github.com/yaad-index/personal-agent-orchestrator/issues/1161)) ([478947a](https://github.com/yaad-index/personal-agent-orchestrator/commit/478947a63c174d527a09da7ba0aca7432993e36e))
* **tags:** deliver batched owner and node logs through tag hooks ([#1151](https://github.com/yaad-index/personal-agent-orchestrator/issues/1151)) ([8c13842](https://github.com/yaad-index/personal-agent-orchestrator/commit/8c1384226869433af6994a9fd04de4c9573d4284))
* **temp:** a temp folder per agent, removed when it ends ([#1160](https://github.com/yaad-index/personal-agent-orchestrator/issues/1160)) ([cdf28be](https://github.com/yaad-index/personal-agent-orchestrator/commit/cdf28bec348bf50135709cc60165135c777ab428))
* **ui:** the /me pages: sign in with a chat code, own agents, approvals, tasks ([#1163](https://github.com/yaad-index/personal-agent-orchestrator/issues/1163)) ([94254b5](https://github.com/yaad-index/personal-agent-orchestrator/commit/94254b52a495418b4555f09f8cfafd94e8d2787d))
* **userapi:** the user API on its own listener with chat-code sign-in ([#1162](https://github.com/yaad-index/personal-agent-orchestrator/issues/1162)) ([7838488](https://github.com/yaad-index/personal-agent-orchestrator/commit/78384887b591c1bcd0a1ba27e10bbe4162a8dbb7))

## [0.50.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.49.0...pao-v0.50.0) (2027-01-01)


### Features

* **access:** use held tags for person access to agents and tools ([#1141](https://github.com/yaad-index/personal-agent-orchestrator/issues/1141)) ([4a98411](https://github.com/yaad-index/personal-agent-orchestrator/commit/4a98411eaf44c9faa9c8711cf35ed731bf8bb81e))
* pass caller identity to features and record who answered approvals ([#1135](https://github.com/yaad-index/personal-agent-orchestrator/issues/1135)) ([956c383](https://github.com/yaad-index/personal-agent-orchestrator/commit/956c383c44e803b4b0c170b92df0a75827f6b525))
* **ui:** show agent ownership on Agents and Watch ([#1134](https://github.com/yaad-index/personal-agent-orchestrator/issues/1134)) ([98ab8cb](https://github.com/yaad-index/personal-agent-orchestrator/commit/98ab8cb2497792a5e6ac30d9a2a8120de0ef589b))


### Bug Fixes

* **tags:** check access against the agent owner and mark admin-only tags ([#1140](https://github.com/yaad-index/personal-agent-orchestrator/issues/1140)) ([6b123ba](https://github.com/yaad-index/personal-agent-orchestrator/commit/6b123ba7f6f5e170641d3b35b97b76588ecc4e78))

## [0.49.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.48.0...pao-v0.49.0) (2026-12-31)


### Features

* **comm:** send private text to a single base-channel handle without storing it ([#1126](https://github.com/yaad-index/personal-agent-orchestrator/issues/1126)) ([55a31c6](https://github.com/yaad-index/personal-agent-orchestrator/commit/55a31c661de73bff3c066e5e9cf3005703e0bd34))
* **ui:** send resumable file uploads to an agent inbox ([#1110](https://github.com/yaad-index/personal-agent-orchestrator/issues/1110)) ([abca7fd](https://github.com/yaad-index/personal-agent-orchestrator/commit/abca7fd948d4e5e4e64df0348c00aca012a5a63c))


### Bug Fixes

* **test:** use webauth.Header in the uploads route test ([#1132](https://github.com/yaad-index/personal-agent-orchestrator/issues/1132)) ([84fd3b5](https://github.com/yaad-index/personal-agent-orchestrator/commit/84fd3b5dc20ba441dd83bfd4f7809a46caba6782))

## [0.48.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.47.0...pao-v0.48.0) (2026-12-31)


### Features

* **config:** report configuration failures across the whole folder ([#1087](https://github.com/yaad-index/personal-agent-orchestrator/issues/1087)) ([5aeec60](https://github.com/yaad-index/personal-agent-orchestrator/commit/5aeec606fc94caa0bfb8ca4d4e26fa20242e581a))
* **dispatch:** match task workers to the owning user ([#1099](https://github.com/yaad-index/personal-agent-orchestrator/issues/1099)) ([59f8019](https://github.com/yaad-index/personal-agent-orchestrator/commit/59f80190f82d6791cee3b09f887d0a9d62c97ba0))
* let agents fetch, quote and react to scoped messages ([#1091](https://github.com/yaad-index/personal-agent-orchestrator/issues/1091)) ([e754c76](https://github.com/yaad-index/personal-agent-orchestrator/commit/e754c769dab78a70a79e90639d82b5c95833d5e6))
* limit notice traffic and agent launches per account ([#1090](https://github.com/yaad-index/personal-agent-orchestrator/issues/1090)) ([84a33ab](https://github.com/yaad-index/personal-agent-orchestrator/commit/84a33ab2a66e0f8382297d70b42362c07bf228ac))
* **metrics:** serve pao's operational metrics at GET /metrics ([#1089](https://github.com/yaad-index/personal-agent-orchestrator/issues/1089)) ([2ee8246](https://github.com/yaad-index/personal-agent-orchestrator/commit/2ee8246159905a7d67348afeb8d935a8d235bd1a))
* **tags:** a tag may require other tags ([#1093](https://github.com/yaad-index/personal-agent-orchestrator/issues/1093)) ([0cedf93](https://github.com/yaad-index/personal-agent-orchestrator/commit/0cedf9312e0ce5ad2235cdf6d80eb536829f933d))
* **tags:** resolve mount paths in environment values and skill files ([#1107](https://github.com/yaad-index/personal-agent-orchestrator/issues/1107)) ([cb4079c](https://github.com/yaad-index/personal-agent-orchestrator/commit/cb4079ce4668f4d5fb4e4b79c5c41b8a80c0600c))
* **task:** migrate user ownership and revoke recorded grants before dispatch ([#1101](https://github.com/yaad-index/personal-agent-orchestrator/issues/1101)) ([4a1175a](https://github.com/yaad-index/personal-agent-orchestrator/commit/4a1175a3272d6cd1b1a2c2f7519ca524e05d77ac))
* **task:** record the requesting agent on tasks and triggers ([#1097](https://github.com/yaad-index/personal-agent-orchestrator/issues/1097)) ([408f63e](https://github.com/yaad-index/personal-agent-orchestrator/commit/408f63e916f1464e65d59d1c5a69b4ebb1badf28))
* **task:** route owner notices to the owning user ([#1098](https://github.com/yaad-index/personal-agent-orchestrator/issues/1098)) ([2047ee0](https://github.com/yaad-index/personal-agent-orchestrator/commit/2047ee09735ea5015d707fe7302a3d71411585d6))
* **task:** scope administration to the owning user ([#1100](https://github.com/yaad-index/personal-agent-orchestrator/issues/1100)) ([709d680](https://github.com/yaad-index/personal-agent-orchestrator/commit/709d68067ecc3d3e5645721b7d4f067540f18455))
* **ui:** compact, filterable tag rows with details on demand ([#1094](https://github.com/yaad-index/personal-agent-orchestrator/issues/1094)) ([57036e2](https://github.com/yaad-index/personal-agent-orchestrator/commit/57036e277557f280b5b48b80e663a06760e0c953))
* **ui:** guide setup until the operator has a reachable channel ([#1088](https://github.com/yaad-index/personal-agent-orchestrator/issues/1088)) ([4098555](https://github.com/yaad-index/personal-agent-orchestrator/commit/4098555339bf96b32f2b986aaa8027e7657f0a72))


### Bug Fixes

* **configsync:** commit pao's own writes and rebase a diverged branch on sync ([#1103](https://github.com/yaad-index/personal-agent-orchestrator/issues/1103)) ([9f24cbc](https://github.com/yaad-index/personal-agent-orchestrator/commit/9f24cbc4fcbd72d4d90fd3bb867151967decc992))

## [0.47.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.46.0...pao-v0.47.0) (2026-12-31)


### Features

* **dispatch:** warn owners once when tasks wait too long ([#1080](https://github.com/yaad-index/personal-agent-orchestrator/issues/1080)) ([e913dbe](https://github.com/yaad-index/personal-agent-orchestrator/commit/e913dbea4dc3a496608ae8b67f29bbfcbda67593))
* **nodeadmin:** node-root grants, remembered allows, gate policy and pao.yaml settings ([#1082](https://github.com/yaad-index/personal-agent-orchestrator/issues/1082)) ([31d3e3a](https://github.com/yaad-index/personal-agent-orchestrator/commit/31d3e3ac32b0649ff8a6acf0d546a64d6dcc32d8))
* **nodeadmin:** node-root secret entries and a secret check ([#1083](https://github.com/yaad-index/personal-agent-orchestrator/issues/1083)) ([839e8b2](https://github.com/yaad-index/personal-agent-orchestrator/commit/839e8b28017b3582c99da1ae2c67a00c701983f7))


### Bug Fixes

* **budget:** keep dispatching on old figures with room and retry failed bootstraps ([#1079](https://github.com/yaad-index/personal-agent-orchestrator/issues/1079)) ([53704f4](https://github.com/yaad-index/personal-agent-orchestrator/commit/53704f48ca58f514db7fa78d805b9edff5a277e5))
* **command:** describe current permission modes in /pao help ([#1068](https://github.com/yaad-index/personal-agent-orchestrator/issues/1068)) ([100aea3](https://github.com/yaad-index/personal-agent-orchestrator/commit/100aea363c7a6f9dfad82d357bfb287f5eb28fa1))
* **dispatch:** never offer a finished or starting one-off as a candidate ([#1073](https://github.com/yaad-index/personal-agent-orchestrator/issues/1073)) ([5b31fe9](https://github.com/yaad-index/personal-agent-orchestrator/commit/5b31fe981936cbaf093427ac6e4ef0718b6726d9))
* **gate:** drop a remembered approval with an unknown scope instead of refusing the policy ([#1069](https://github.com/yaad-index/personal-agent-orchestrator/issues/1069)) ([7a62745](https://github.com/yaad-index/personal-agent-orchestrator/commit/7a627453fa61ac4130e186f69a06a2fae318b1ae))
* **gate:** refuse duplicate keys in tool arguments ([#1078](https://github.com/yaad-index/personal-agent-orchestrator/issues/1078)) ([b8f8745](https://github.com/yaad-index/personal-agent-orchestrator/commit/b8f8745870eb7c63cc1e703053d052632f970dd1))
* **nodeadmin:** include local API refusal reasons in node act errors ([#1066](https://github.com/yaad-index/personal-agent-orchestrator/issues/1066)) ([806ba0c](https://github.com/yaad-index/personal-agent-orchestrator/commit/806ba0c98f2df8835f58ba4c9bcabd86f7fc7ba7))
* **notices:** report successful reloads at info and classify operator notices ([#1064](https://github.com/yaad-index/personal-agent-orchestrator/issues/1064)) ([72adfc8](https://github.com/yaad-index/personal-agent-orchestrator/commit/72adfc832c798787503147600f86a5fdf0b22df9))
* **task:** free agents while blocked tasks wait for an answer ([#1081](https://github.com/yaad-index/personal-agent-orchestrator/issues/1081)) ([17804d7](https://github.com/yaad-index/personal-agent-orchestrator/commit/17804d754e4074e4694f5fb2ad2003624f288c8e))

## [0.46.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.45.0...pao-v0.46.0) (2026-12-30)


### Features

* **notices:** bold (pao)(level) prefix in chat, without escaped brackets ([#1055](https://github.com/yaad-index/personal-agent-orchestrator/issues/1055)) ([aa86f4d](https://github.com/yaad-index/personal-agent-orchestrator/commit/aa86f4d4b21b4fc54dbd5b60478fa638a34bda25))
* **skills:** ship skill bundles with the configuration folder ([#1061](https://github.com/yaad-index/personal-agent-orchestrator/issues/1061)) ([24d0efe](https://github.com/yaad-index/personal-agent-orchestrator/commit/24d0efe5c4b471518af365b5031f05d54b2c771d))


### Bug Fixes

* **egress:** a 401 that refuses the form a secret was sent in is not a refused secret ([#1060](https://github.com/yaad-index/personal-agent-orchestrator/issues/1060)) ([6cbc141](https://github.com/yaad-index/personal-agent-orchestrator/commit/6cbc141eb0b6f5e608875703abb09175a77c24aa))
* **egress:** authorize a one-off's first request during launch ([#1056](https://github.com/yaad-index/personal-agent-orchestrator/issues/1056)) ([1a337ae](https://github.com/yaad-index/personal-agent-orchestrator/commit/1a337ae7ee5755d3ecd8e5f8f3a6ee02b20ba4e8))
* **task:** recognize private transcripts removed during one-off teardown ([#1054](https://github.com/yaad-index/personal-agent-orchestrator/issues/1054)) ([56899a5](https://github.com/yaad-index/personal-agent-orchestrator/commit/56899a5a4b23760157189fea3b7baf289ef31833))

## [0.45.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.44.0...pao-v0.45.0) (2026-12-30)


### Features

* **nodeadmin:** gate operator actions across the local UI and CLI ([#1047](https://github.com/yaad-index/personal-agent-orchestrator/issues/1047)) ([12de4e7](https://github.com/yaad-index/personal-agent-orchestrator/commit/12de4e731ca832472711228dfab68795a8e0e95a))
* **nodeadmin:** manage trigger definitions and runtime across the node ([#1043](https://github.com/yaad-index/personal-agent-orchestrator/issues/1043)) ([269245b](https://github.com/yaad-index/personal-agent-orchestrator/commit/269245b976e9aa68e4538fd1bc9fe1e2b5448fa7))
* **task:** ask operators to accept agent-made tasks on their permission channel ([#1051](https://github.com/yaad-index/personal-agent-orchestrator/issues/1051)) ([a70151c](https://github.com/yaad-index/personal-agent-orchestrator/commit/a70151c564c7f449f9ad95a2b385da18dd01f9a6))


### Bug Fixes

* **gate:** leave a hook call of pao's tool to pao's own judgement ([#1049](https://github.com/yaad-index/personal-agent-orchestrator/issues/1049)) ([b5ee559](https://github.com/yaad-index/personal-agent-orchestrator/commit/b5ee559e202c25fb4c3f4d007ed41161582cb714))

## [0.44.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.43.0...pao-v0.44.0) (2026-12-30)


### ⚠ BREAKING CHANGES

* **agents:** remove configured agents; every agent starts from a profile ([#1038](https://github.com/yaad-index/personal-agent-orchestrator/issues/1038))

### Features

* **agents:** remove configured agents; every agent starts from a profile ([#1038](https://github.com/yaad-index/personal-agent-orchestrator/issues/1038)) ([af26611](https://github.com/yaad-index/personal-agent-orchestrator/commit/af26611ed0d98d7ef9e860bcfcac63b987c6cde2))
* **nodeadmin:** read bounded node and supervisor logs ([#1037](https://github.com/yaad-index/personal-agent-orchestrator/issues/1037)) ([a8bc1e7](https://github.com/yaad-index/personal-agent-orchestrator/commit/a8bc1e7cd257a13602f494c425ad76611985d8d0))
* **notices:** notice levels, with every notice kept in a person's operational folder ([#1041](https://github.com/yaad-index/personal-agent-orchestrator/issues/1041)) ([768b382](https://github.com/yaad-index/personal-agent-orchestrator/commit/768b382de326470806794b2e321d2d048f084f3e))
* **trigger:** load trigger templates from the config folder ([#1036](https://github.com/yaad-index/personal-agent-orchestrator/issues/1036)) ([ac78526](https://github.com/yaad-index/personal-agent-orchestrator/commit/ac785263566e9d5e1682463d04a51301196e8850))

## [0.43.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.42.0...pao-v0.43.0) (2026-12-29)


### Features

* **comm:** optionally echo voice notes after delivery ([#1027](https://github.com/yaad-index/personal-agent-orchestrator/issues/1027)) ([59b993c](https://github.com/yaad-index/personal-agent-orchestrator/commit/59b993c2f6c103f9e43a4be0f5ab49c36fb2a6f7))
* **daemon:** resume stale agents automatically at a safe point ([#1022](https://github.com/yaad-index/personal-agent-orchestrator/issues/1022)) ([c0e6bab](https://github.com/yaad-index/personal-agent-orchestrator/commit/c0e6babb2a138a85892582ed11dfd999b0611ec9))
* **mounts:** announce pending mount changes, release mounts on end, add mount commands ([#1028](https://github.com/yaad-index/personal-agent-orchestrator/issues/1028)) ([b44fcd5](https://github.com/yaad-index/personal-agent-orchestrator/commit/b44fcd55f564d3fe4bd882073aa8dd5efaa8e9b2))


### Bug Fixes

* **agents:** offer restart with resume for temporary agents ([#1021](https://github.com/yaad-index/personal-agent-orchestrator/issues/1021)) ([d4e63f1](https://github.com/yaad-index/personal-agent-orchestrator/commit/d4e63f1a96dc2bcb74926acb67f50ee60718521e)), refs [#1019](https://github.com/yaad-index/personal-agent-orchestrator/issues/1019)

## [0.42.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.41.0...pao-v0.42.0) (2026-12-29)


### Features

* **agents:** restart configured agents in their recorded conversation ([#1015](https://github.com/yaad-index/personal-agent-orchestrator/issues/1015)) ([f709ea9](https://github.com/yaad-index/personal-agent-orchestrator/commit/f709ea9519b0d695000fa34270958c6b415e40c7))
* **ui:** sync a git-backed configuration from the Node page ([#1012](https://github.com/yaad-index/personal-agent-orchestrator/issues/1012)) ([1167557](https://github.com/yaad-index/personal-agent-orchestrator/commit/1167557c3baf922971ffa449589331a76d49b98a))

## [0.41.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.40.0...pao-v0.41.0) (2026-12-29)


### Features

* **nodeadmin:** commit and push an agent's change on a git-sourced folder ([#994](https://github.com/yaad-index/personal-agent-orchestrator/issues/994)) ([1055cdb](https://github.com/yaad-index/personal-agent-orchestrator/commit/1055cdb8893dfb6b6f72f52dcdc1d05d27d372d9))
* **task:** retry idle assignments after 30 minutes by default ([#987](https://github.com/yaad-index/personal-agent-orchestrator/issues/987)) ([2829558](https://github.com/yaad-index/personal-agent-orchestrator/commit/28295588823417c1066dcda64144a2168b75dd93))


### Bug Fixes

* **daemon:** show the running release tag on the Node page ([#985](https://github.com/yaad-index/personal-agent-orchestrator/issues/985)) ([65553d7](https://github.com/yaad-index/personal-agent-orchestrator/commit/65553d7a0146f3dc0348598d3ae57b205d94a72d))
* **egress:** create missing tag mount sources before binding ([#991](https://github.com/yaad-index/personal-agent-orchestrator/issues/991)) ([a010e3a](https://github.com/yaad-index/personal-agent-orchestrator/commit/a010e3a134970352869a26b5d682a15aed2f48cd))
* **gate:** leave read-only node-admin acts green ([#992](https://github.com/yaad-index/personal-agent-orchestrator/issues/992)) ([54c9e6f](https://github.com/yaad-index/personal-agent-orchestrator/commit/54c9e6feac33df1e5305c303ba9d5d14c02a2d49))

## [0.40.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.39.0...pao-v0.40.0) (2026-12-28)


### Features

* **ui:** show every grant a tag gives in the tag dialog ([#981](https://github.com/yaad-index/personal-agent-orchestrator/issues/981)) ([9678556](https://github.com/yaad-index/personal-agent-orchestrator/commit/96785565a021b6c32388c5c9c9cb70d0ce50087d))


### Bug Fixes

* **ui:** rename the Agents page launch section to “Start an agent” ([#979](https://github.com/yaad-index/personal-agent-orchestrator/issues/979)) ([44a3176](https://github.com/yaad-index/personal-agent-orchestrator/commit/44a3176a2f6300add4c3ad036fa817f7b42a6706))

## [0.39.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.38.0...pao-v0.39.0) (2026-12-28)


### Features

* **nodeadmin:** list and read saved tag definitions ([#976](https://github.com/yaad-index/personal-agent-orchestrator/issues/976)) ([89f2afd](https://github.com/yaad-index/personal-agent-orchestrator/commit/89f2afd78acf359264f2c020901465c81ebaeff7))
* **ui:** show the current task on each active agent card ([#973](https://github.com/yaad-index/personal-agent-orchestrator/issues/973)) ([c8493f0](https://github.com/yaad-index/personal-agent-orchestrator/commit/c8493f05b39142fba7631274a9d63d9d7599380c))


### Dependencies

* bump github.com/disgoorg/disgo from 0.20.1-0.20261116223422-05fe0f6826ff to 0.21.0 in the go-minor-patch group ([#967](https://github.com/yaad-index/personal-agent-orchestrator/issues/967)) ([0ab8f38](https://github.com/yaad-index/personal-agent-orchestrator/commit/0ab8f386fa2554e7252a6d0e1c50a86395d66df4))

## [0.38.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.37.0...pao-v0.38.0) (2026-12-28)


### Features

* **egress:** fill authorized secret placeholders in URL paths ([#970](https://github.com/yaad-index/personal-agent-orchestrator/issues/970)) ([d2927a8](https://github.com/yaad-index/personal-agent-orchestrator/commit/d2927a861ea8097ae276aa30eba3e84fe39aaaf8))

## [0.37.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.36.0...pao-v0.37.0) (2026-12-28)


### Features

* **trigger:** one template type, run by hand, by call or on a schedule ([#961](https://github.com/yaad-index/personal-agent-orchestrator/issues/961)) ([1ac1485](https://github.com/yaad-index/personal-agent-orchestrator/commit/1ac1485c184f8754de3f7080597cfe8718123cc6))
* **trigger:** skip duplicate tasks for active template targets ([#966](https://github.com/yaad-index/personal-agent-orchestrator/issues/966)) ([09b58ca](https://github.com/yaad-index/personal-agent-orchestrator/commit/09b58ca1d0db58078f5312615e0e371d2a6416af))
* **update:** check and install node releases from Advanced ([#959](https://github.com/yaad-index/personal-agent-orchestrator/issues/959)) ([4aba329](https://github.com/yaad-index/personal-agent-orchestrator/commit/4aba329eea3f014421296d7828dd6997ab6c4a42))


### Bug Fixes

* **channels:** persist paired agent assignments and restore managed output routes ([#962](https://github.com/yaad-index/personal-agent-orchestrator/issues/962)) ([79c3301](https://github.com/yaad-index/personal-agent-orchestrator/commit/79c3301540d5040ab8d92b23c5d40affcf0b3913))
* **codex:** allow workspace edits in confined launch profiles ([#965](https://github.com/yaad-index/personal-agent-orchestrator/issues/965)) ([d788d82](https://github.com/yaad-index/personal-agent-orchestrator/commit/d788d82c45ded0c60862317157469f8797680ea4))

## [0.36.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.35.0...pao-v0.36.0) (2026-12-28)


### Features

* **identity:** route notifications and permission asks independently per person ([#956](https://github.com/yaad-index/personal-agent-orchestrator/issues/956)) ([0eb149f](https://github.com/yaad-index/personal-agent-orchestrator/commit/0eb149f909f04f81204f2ccbd1b1097b7758a08f))
* **update:** the node updates its own build, with no agent involved ([#954](https://github.com/yaad-index/personal-agent-orchestrator/issues/954)) ([27baa12](https://github.com/yaad-index/personal-agent-orchestrator/commit/27baa1268642d6a00533beb81d9c2e36500a5933))

## [0.35.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.34.1...pao-v0.35.0) (2026-12-28)


### Features

* **config:** reserve operator-marked credentials for MCP bindings ([#951](https://github.com/yaad-index/personal-agent-orchestrator/issues/951)) ([3bd75d8](https://github.com/yaad-index/personal-agent-orchestrator/commit/3bd75d801f451ee847dd8a6da789b5a53443eb0d))
* **nodeadmin:** gated update_node tool to update the node's build ([#948](https://github.com/yaad-index/personal-agent-orchestrator/issues/948)) ([fa5d360](https://github.com/yaad-index/personal-agent-orchestrator/commit/fa5d3604252f269efb11394883d843185b5de853))
* **nodeadmin:** let node-root manage proxied URL MCP servers ([#953](https://github.com/yaad-index/personal-agent-orchestrator/issues/953)) ([f59ca49](https://github.com/yaad-index/personal-agent-orchestrator/commit/f59ca499003c3abb77d04ac5339890286201d550))

## [0.34.1](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.34.0...pao-v0.34.1) (2026-12-27)


### Bug Fixes

* **egress:** allow tagged SSH tunnels to node interface addresses ([#949](https://github.com/yaad-index/personal-agent-orchestrator/issues/949)) ([c8b2dcf](https://github.com/yaad-index/personal-agent-orchestrator/commit/c8b2dcf051c02b7c1a123e6de254142d6b133258))
* **launch:** explain why profiles are unavailable for fresh launches ([#945](https://github.com/yaad-index/personal-agent-orchestrator/issues/945)) ([579519d](https://github.com/yaad-index/personal-agent-orchestrator/commit/579519d7cbfa44cc4ac03d3a561419c6b315a138))

## [0.34.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.33.0...pao-v0.34.0) (2026-12-27)


### Features

* **task:** hold an unaccepted operator task until accepted, and add reject ([#940](https://github.com/yaad-index/personal-agent-orchestrator/issues/940)) ([bc2d1ee](https://github.com/yaad-index/personal-agent-orchestrator/commit/bc2d1eec0cafa12793539719e4345a98323e3793))
* **ui:** show secret and environment names separately on tags ([#942](https://github.com/yaad-index/personal-agent-orchestrator/issues/942)) ([dd6c64c](https://github.com/yaad-index/personal-agent-orchestrator/commit/dd6c64c6a2e6ecc33429ff8b1843b13aff2c03d2))


### Bug Fixes

* **egress:** open a tag's ssh destination by the carried tags, not the run's signing ([#943](https://github.com/yaad-index/personal-agent-orchestrator/issues/943)) ([e481dac](https://github.com/yaad-index/personal-agent-orchestrator/commit/e481dac77a52ba481c35753c249c313f750bc966)), refs [#919](https://github.com/yaad-index/personal-agent-orchestrator/issues/919)
* **task:** explain creation refusals and dispatch access failures ([#938](https://github.com/yaad-index/personal-agent-orchestrator/issues/938)) ([1f51679](https://github.com/yaad-index/personal-agent-orchestrator/commit/1f51679cd3cc6d3d07a661c4c4dcf917440e4fb8))

## [0.33.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.32.0...pao-v0.33.0) (2026-12-27)


### Features

* **config:** node-admin and node-root substrate for managing the node (ADR-0137) ([#934](https://github.com/yaad-index/personal-agent-orchestrator/issues/934)) ([3319878](https://github.com/yaad-index/personal-agent-orchestrator/commit/3319878d28475c7aa65ed4a2dcb1217e4bb8e7f5))
* **nodeadmin:** manage accounts, channels, person settings and triggers ([#936](https://github.com/yaad-index/personal-agent-orchestrator/issues/936)) ([80a043f](https://github.com/yaad-index/personal-agent-orchestrator/commit/80a043f733109c7ae8930a687ce60f43c7709355))
* **nodeadmin:** manage profiles and tag bundles through gated tools ([#935](https://github.com/yaad-index/personal-agent-orchestrator/issues/935)) ([17f9568](https://github.com/yaad-index/personal-agent-orchestrator/commit/17f956854a567e933b5f75c88234c0ae8acb7919))
* **nodeadmin:** restart the node from inside, gated, with a loop guard (ADR-0137) ([#937](https://github.com/yaad-index/personal-agent-orchestrator/issues/937)) ([4f6635a](https://github.com/yaad-index/personal-agent-orchestrator/commit/4f6635a1ac27d69a06cee544bc4345b76678ae0a))
* **ui:** show the agent profile separately from tags ([#924](https://github.com/yaad-index/personal-agent-orchestrator/issues/924)) ([5d38db5](https://github.com/yaad-index/personal-agent-orchestrator/commit/5d38db5d4cc0d438c6b0c4eb8ebf46956d573bde))

## [0.32.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.31.0...pao-v0.32.0) (2026-12-27)


### Features

* **egress:** allow tagged SSH destinations through configured LAN blocks ([#920](https://github.com/yaad-index/personal-agent-orchestrator/issues/920)) ([6220f0c](https://github.com/yaad-index/personal-agent-orchestrator/commit/6220f0cd7b318c825fb87afd20516b9caac41ccb))

## [0.31.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.30.0...pao-v0.31.0) (2026-12-27)


### Features

* **config:** export literal tag environment variables at agent launch ([#917](https://github.com/yaad-index/personal-agent-orchestrator/issues/917)) ([fc58c09](https://github.com/yaad-index/personal-agent-orchestrator/commit/fc58c09923758c5a93c2144d9519ee310fcb7d6d))

## [0.30.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.29.0...pao-v0.30.0) (2026-12-26)


### Features

* **launch:** profiles are provider-model pairs, workflow rides on tags ([#915](https://github.com/yaad-index/personal-agent-orchestrator/issues/915)) ([388bf3d](https://github.com/yaad-index/personal-agent-orchestrator/commit/388bf3d8004aec85c891ef1a58f817afe386b719))
* **ui:** serve the docs from the binary at /docs ([#912](https://github.com/yaad-index/personal-agent-orchestrator/issues/912)) ([dae7ffb](https://github.com/yaad-index/personal-agent-orchestrator/commit/dae7ffbc222df89e3a58f92660636f9147da47c1))

## [0.29.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.28.0...pao-v0.29.0) (2026-12-26)


### Features

* **config:** validate launch tags against the tags registry ([#904](https://github.com/yaad-index/personal-agent-orchestrator/issues/904)) ([8cf623a](https://github.com/yaad-index/personal-agent-orchestrator/commit/8cf623aca8936c7071d0f78c7fa675c7e0899432))
* **harvest:** record profiles and resume launches from readable seeds ([#908](https://github.com/yaad-index/personal-agent-orchestrator/issues/908)) ([bb53e3b](https://github.com/yaad-index/personal-agent-orchestrator/commit/bb53e3bb57ed852ec71003888042fd16642e5e3b))
* **launch:** start agents from a profile and explicit tags ([#905](https://github.com/yaad-index/personal-agent-orchestrator/issues/905)) ([cae1784](https://github.com/yaad-index/personal-agent-orchestrator/commit/cae1784f7aa35603d2e51be84d6fed1120577fed))
* **migrate:** convert recipes to profiles and cut over (ADR 0136) ([#910](https://github.com/yaad-index/personal-agent-orchestrator/issues/910)) ([777704b](https://github.com/yaad-index/personal-agent-orchestrator/commit/777704be2fa3eef51a32dffbe27349ea016a8a70))
* **ui:** launch with profile settings, registered tags and harvests ([#911](https://github.com/yaad-index/personal-agent-orchestrator/issues/911)) ([1b52393](https://github.com/yaad-index/personal-agent-orchestrator/commit/1b523931ef6d4dc938e4eec57a4fe0fbcae7c2e1))


### Bug Fixes

* **tasks:** let operators dismiss every item in Needs attention ([#895](https://github.com/yaad-index/personal-agent-orchestrator/issues/895)) ([ec1b109](https://github.com/yaad-index/personal-agent-orchestrator/commit/ec1b109bc6e89f926d919a968b68112fcffae7d7))

## [0.28.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.27.1...pao-v0.28.0) (2026-12-26)


### Features

* **tasks:** dismiss a failed task from needs-attention ([#891](https://github.com/yaad-index/personal-agent-orchestrator/issues/891)) ([3c456b4](https://github.com/yaad-index/personal-agent-orchestrator/commit/3c456b4961658deb3a2216b947b56f10118a4f8e))

## [0.27.1](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.27.0...pao-v0.27.1) (2026-12-26)


### Bug Fixes

* **codex:** revalidate mounted memory before adoption ([#888](https://github.com/yaad-index/personal-agent-orchestrator/issues/888)) ([3f46409](https://github.com/yaad-index/personal-agent-orchestrator/commit/3f46409b2a21ac073d54db85e77edd2e76c17515))

## [0.27.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.26.0...pao-v0.27.0) (2026-12-26)


### Features

* **control:** recognize readiness by the input prompt's shape, not banner text ([#863](https://github.com/yaad-index/personal-agent-orchestrator/issues/863)) ([359db35](https://github.com/yaad-index/personal-agent-orchestrator/commit/359db355c556660c63e03135d9bf61136f15bf0e))
* **trigger:** allow a task title per firing ([#884](https://github.com/yaad-index/personal-agent-orchestrator/issues/884)) ([8d3315d](https://github.com/yaad-index/personal-agent-orchestrator/commit/8d3315d0c7e78d800bbd746b798d7668f3772a92))

## [0.26.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.25.3...pao-v0.26.0) (2026-12-26)


### Features

* **config:** sync git-sourced config, validate on sync, manual rollback ([#570](https://github.com/yaad-index/personal-agent-orchestrator/issues/570)) ([#878](https://github.com/yaad-index/personal-agent-orchestrator/issues/878)) ([b4edf31](https://github.com/yaad-index/personal-agent-orchestrator/commit/b4edf31e28aed9c2c6d0ac12e00f62246fe96ca9))
* **task:** keep a one-off's transcript with its harvest for audit ([#877](https://github.com/yaad-index/personal-agent-orchestrator/issues/877)) ([8b91ef9](https://github.com/yaad-index/personal-agent-orchestrator/commit/8b91ef93783bcabf84b8ea4c33273d390bd43cc9))
* **tasks:** choose a dedicated worker output channel at launch ([#876](https://github.com/yaad-index/personal-agent-orchestrator/issues/876)) ([39ffaa9](https://github.com/yaad-index/personal-agent-orchestrator/commit/39ffaa9a1d3b91c9caabb76d6dd330450b4df729))
* **ui:** surface failed, canceled and stuck tasks and let them be retried ([#872](https://github.com/yaad-index/personal-agent-orchestrator/issues/872)) ([bfa5603](https://github.com/yaad-index/personal-agent-orchestrator/commit/bfa56032a5553d519cf65e0707ad85a5abaa1b74))


### Bug Fixes

* **budget:** allow dispatch when a configured reader cannot report usage ([#870](https://github.com/yaad-index/personal-agent-orchestrator/issues/870)) ([ab2cc0f](https://github.com/yaad-index/personal-agent-orchestrator/commit/ab2cc0f6e1247eb933b98e07bd2bec977869e6dd))
* **codex:** manage the confined gate and show pending browser starts ([#854](https://github.com/yaad-index/personal-agent-orchestrator/issues/854)) ([27199e0](https://github.com/yaad-index/personal-agent-orchestrator/commit/27199e05c3009b9a9ac6dcaa151790da686c56a7))
* **codex:** reject unsupported disposable memory mounts before launch ([#874](https://github.com/yaad-index/personal-agent-orchestrator/issues/874)) ([569fb95](https://github.com/yaad-index/personal-agent-orchestrator/commit/569fb95e9023eaa70521b9b5eb0b5e6e4d1cb1e6))
* **daemon:** surface every session a restart could not take back ([#871](https://github.com/yaad-index/personal-agent-orchestrator/issues/871)) ([bb3841e](https://github.com/yaad-index/personal-agent-orchestrator/commit/bb3841e767d8e1d33b2f487683d5cfd9ebb83235))
* **task:** detect exited assignees on the dispatch timer ([#882](https://github.com/yaad-index/personal-agent-orchestrator/issues/882)) ([35cb9f4](https://github.com/yaad-index/personal-agent-orchestrator/commit/35cb9f4dbfce14dd1dd92b62072f2be470fe6775))
* **task:** log a held mount once across worker retries ([#881](https://github.com/yaad-index/personal-agent-orchestrator/issues/881)) ([148e5f1](https://github.com/yaad-index/personal-agent-orchestrator/commit/148e5f15366e6c010423414f80162c1142583d7e))
* **tasks:** surface interrupted turns and hold automatic retries ([#875](https://github.com/yaad-index/personal-agent-orchestrator/issues/875)) ([13917b9](https://github.com/yaad-index/personal-agent-orchestrator/commit/13917b9c68c272b76b563169443ed912f2b02057))

## [0.25.3](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.25.2...pao-v0.25.3) (2026-12-25)


### Bug Fixes

* **daemon:** restart agents with the current mount tags ([#866](https://github.com/yaad-index/personal-agent-orchestrator/issues/866)) ([dff5f00](https://github.com/yaad-index/personal-agent-orchestrator/commit/dff5f00bd1bfd2f671e8c99fa40987e26afd7cfd))
* **task:** dispatch the first assignable task in FIFO order, drop the backoff ([#867](https://github.com/yaad-index/personal-agent-orchestrator/issues/867)) ([6046048](https://github.com/yaad-index/personal-agent-orchestrator/commit/6046048c07dcf53bd1de31f9c8fb90d4f55cbe56)), refs [#864](https://github.com/yaad-index/personal-agent-orchestrator/issues/864)

## [0.25.2](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.25.1...pao-v0.25.2) (2026-12-25)


### Bug Fixes

* **codex:** pass confined proxy settings and tagged placeholders to shell commands ([#862](https://github.com/yaad-index/personal-agent-orchestrator/issues/862)) ([4e086d6](https://github.com/yaad-index/personal-agent-orchestrator/commit/4e086d685445fffb93a8f4bded006feb5b71d386))
* **daemon:** derive an agent's transcript read-path from its home ([#845](https://github.com/yaad-index/personal-agent-orchestrator/issues/845)) ([80fd0a5](https://github.com/yaad-index/personal-agent-orchestrator/commit/80fd0a5c21773bb9a5e56e6b7df62c67b462f10c))

## [0.25.1](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.25.0...pao-v0.25.1) (2026-12-25)


### Bug Fixes

* **codex:** enable native memory when a tag supplies a memory folder ([#858](https://github.com/yaad-index/personal-agent-orchestrator/issues/858)) ([728e6e0](https://github.com/yaad-index/personal-agent-orchestrator/commit/728e6e04433bdbde24543ee2cd51fea72308ca68))
* **task:** wait and back off instead of failing when no agent is available ([#855](https://github.com/yaad-index/personal-agent-orchestrator/issues/855)) ([41d5dd8](https://github.com/yaad-index/personal-agent-orchestrator/commit/41d5dd8339b551bb239be82d75d154b74ff14c10))

## [0.25.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.24.0...pao-v0.25.0) (2026-12-25)


### Features

* **config:** one configuration folder of text files, people as directories ([#844](https://github.com/yaad-index/personal-agent-orchestrator/issues/844)) ([d275ee5](https://github.com/yaad-index/personal-agent-orchestrator/commit/d275ee564bfb4138966c1b9786f7d2f92a1799ba))


### Bug Fixes

* **codex:** expose the Code Mode host and launch agents in embedded mode ([#850](https://github.com/yaad-index/personal-agent-orchestrator/issues/850)) ([b2e5b36](https://github.com/yaad-index/personal-agent-orchestrator/commit/b2e5b3679a5ae812c0bc9ff68bc1b71e5a1de8c2))

## [0.24.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.23.0...pao-v0.24.0) (2026-12-25)


### Features

* **codex:** prepare confined recipe settings and verify the live gate ([#833](https://github.com/yaad-index/personal-agent-orchestrator/issues/833)) ([f52ed44](https://github.com/yaad-index/personal-agent-orchestrator/commit/f52ed44ec1d542d47cbfa1cb137a8dd7b9e266a5))
* each Claude Code agent keeps its state in a home of its own ([#799](https://github.com/yaad-index/personal-agent-orchestrator/issues/799) S5) ([#823](https://github.com/yaad-index/personal-agent-orchestrator/issues/823)) ([2659717](https://github.com/yaad-index/personal-agent-orchestrator/commit/2659717317c3aa599130827081e137e146e6abbf))
* **temp:** run read-only Codex reviewers with the owner’s shared login ([#834](https://github.com/yaad-index/personal-agent-orchestrator/issues/834)) ([4b92fe3](https://github.com/yaad-index/personal-agent-orchestrator/commit/4b92fe346bdbe248f612ece87082d9e8cf26b662))
* **ui:** show activity and last activity time on agent cards ([#819](https://github.com/yaad-index/personal-agent-orchestrator/issues/819)) ([2e4724e](https://github.com/yaad-index/personal-agent-orchestrator/commit/2e4724e9b1f0327cb4a4ea40ed6912be1a729a54))


### Bug Fixes

* **egress:** back confined agent homes with private disk storage ([#836](https://github.com/yaad-index/personal-agent-orchestrator/issues/836)) ([e38811a](https://github.com/yaad-index/personal-agent-orchestrator/commit/e38811a313d65a925c608152a2c6341496fbf034))

## [0.23.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.22.0...pao-v0.23.0) (2026-12-24)


### Features

* a secret reaches an agent only through a tag it carries ([#799](https://github.com/yaad-index/personal-agent-orchestrator/issues/799) S3) ([#815](https://github.com/yaad-index/personal-agent-orchestrator/issues/815)) ([31144a9](https://github.com/yaad-index/personal-agent-orchestrator/commit/31144a9e0d7704ba71940a33e43b5dd8207126a7))
* agents run under a tmux server with an allow-listed environment ([#799](https://github.com/yaad-index/personal-agent-orchestrator/issues/799) S6) ([#822](https://github.com/yaad-index/personal-agent-orchestrator/issues/822)) ([d7f2da7](https://github.com/yaad-index/personal-agent-orchestrator/commit/d7f2da792ffb96fc783f8d9cbf172f801d1736c8))
* **egress:** allow home network destinations ([#799](https://github.com/yaad-index/personal-agent-orchestrator/issues/799) S8) ([#821](https://github.com/yaad-index/personal-agent-orchestrator/issues/821)) ([a4c12fd](https://github.com/yaad-index/personal-agent-orchestrator/commit/a4c12fdcae33a1a1289248c06d8e6b5da904a885))
* the gate asks for the agent its token belongs to, never a name ([#818](https://github.com/yaad-index/personal-agent-orchestrator/issues/818)) ([2ab4044](https://github.com/yaad-index/personal-agent-orchestrator/commit/2ab40443db03adab5dfa1b35855d082d3d2559f4)), refs [#799](https://github.com/yaad-index/personal-agent-orchestrator/issues/799)

## [0.22.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.21.0...pao-v0.22.0) (2026-12-24)


### Features

* a channel's owner steers it, and only the owner binds to it (ADR-0128, part 1) ([#796](https://github.com/yaad-index/personal-agent-orchestrator/issues/796)) ([f80499d](https://github.com/yaad-index/personal-agent-orchestrator/commit/f80499d9b8949215222b4a0a537aed441501eab3))
* a known person claims an open channel, and a new owner clears the old one's bindings (ADR-0128, part 2) ([#797](https://github.com/yaad-index/personal-agent-orchestrator/issues/797)) ([8554f99](https://github.com/yaad-index/personal-agent-orchestrator/commit/8554f99c4946a7b46ca571d5ff326c305440ea4a))
* every agent runs sandboxed where the node can, whatever its mode ([#799](https://github.com/yaad-index/personal-agent-orchestrator/issues/799) S1+S2) ([#812](https://github.com/yaad-index/personal-agent-orchestrator/issues/812)) ([42b6a15](https://github.com/yaad-index/personal-agent-orchestrator/commit/42b6a15282d2e29c9acdc0a776387ddd339da7b0))


### Bug Fixes

* an agent whose home is hidden finds its tag folders there too ([#810](https://github.com/yaad-index/personal-agent-orchestrator/issues/810)) ([f3ed905](https://github.com/yaad-index/personal-agent-orchestrator/commit/f3ed90586046d68d97608a1d1c35d604acee47a4)), refs [#629](https://github.com/yaad-index/personal-agent-orchestrator/issues/629)

## [0.21.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.20.0...pao-v0.21.0) (2026-12-23)


### Features

* **codex:** keep private memories and share them through mount tags ([#794](https://github.com/yaad-index/personal-agent-orchestrator/issues/794)) ([813abf5](https://github.com/yaad-index/personal-agent-orchestrator/commit/813abf56c87d022b7ae8d8e7b0f67136df3e4228))
* **config:** spawn checks, recipes, task settings, defaults and labels read the configuration in effect ([#507](https://github.com/yaad-index/personal-agent-orchestrator/issues/507)) ([#789](https://github.com/yaad-index/personal-agent-orchestrator/issues/789)) ([486bf65](https://github.com/yaad-index/personal-agent-orchestrator/commit/486bf6530df88c10aae9c726b9973629e2270dc9))
* pao reload, SIGHUP and a report put a new configuration in effect ([#507](https://github.com/yaad-index/personal-agent-orchestrator/issues/507), slice 5) ([#790](https://github.com/yaad-index/personal-agent-orchestrator/issues/790)) ([2aee036](https://github.com/yaad-index/personal-agent-orchestrator/commit/2aee036ec395283821583ca3007e814a85bb97ad))
* remove the governor (ADR-0048) ([#787](https://github.com/yaad-index/personal-agent-orchestrator/issues/787)) ([60bb4bf](https://github.com/yaad-index/personal-agent-orchestrator/commit/60bb4bfacb5d59d0a91e0ee428b694c761f60960))
* **ui:** a caveats page and a per-agent caveat indicator ([#793](https://github.com/yaad-index/personal-agent-orchestrator/issues/793)) ([3961a05](https://github.com/yaad-index/personal-agent-orchestrator/commit/3961a050be164154c77f42508e28a21a40c19e93)), refs [#513](https://github.com/yaad-index/personal-agent-orchestrator/issues/513)
* **ui:** a dismissible banner for each condition the operator must know of ([#767](https://github.com/yaad-index/personal-agent-orchestrator/issues/767)) ([#792](https://github.com/yaad-index/personal-agent-orchestrator/issues/792)) ([a2b669f](https://github.com/yaad-index/personal-agent-orchestrator/commit/a2b669f9e1843c09b5bb8f1fcef689acf4632f22))

## [0.20.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.19.1...pao-v0.20.0) (2026-12-23)


### Features

* **agents:** assign configured agent homes before driver startup ([#704](https://github.com/yaad-index/personal-agent-orchestrator/issues/704)) ([acb68f2](https://github.com/yaad-index/personal-agent-orchestrator/commit/acb68f21c6f75c11beaef72f4c22865d2a566199))
* **agents:** show the working directory of local configured agents ([#736](https://github.com/yaad-index/personal-agent-orchestrator/issues/736)) ([66ac68a](https://github.com/yaad-index/personal-agent-orchestrator/commit/66ac68a34e7c6de05d76dca7e64b9836c1e6ea4e))
* **backend:** mount driver settings in assigned agent homes ([#709](https://github.com/yaad-index/personal-agent-orchestrator/issues/709)) ([602738b](https://github.com/yaad-index/personal-agent-orchestrator/commit/602738bfe911f5328ad7a5a4c6f74e8c6e6f083f))
* **codex:** bind native session events to exact rollout paths ([#751](https://github.com/yaad-index/personal-agent-orchestrator/issues/751)) ([a12d731](https://github.com/yaad-index/personal-agent-orchestrator/commit/a12d731c5c4e8318d66425e008319367743ed8b1))
* **codex:** build the managed app-server and tmux client command in the adapter ([#783](https://github.com/yaad-index/personal-agent-orchestrator/issues/783)) ([e19ce04](https://github.com/yaad-index/personal-agent-orchestrator/commit/e19ce042ac30baf4551957f9962289e49acb1af0))
* **codex:** check native account identity during managed worker inspection ([#732](https://github.com/yaad-index/personal-agent-orchestrator/issues/732)) ([f6f5c87](https://github.com/yaad-index/personal-agent-orchestrator/commit/f6f5c875def5afd32e96f8bb72eb7c9e8b4286a3))
* **codex:** recheck a managed writer from private restart evidence ([#745](https://github.com/yaad-index/personal-agent-orchestrator/issues/745)) ([b57197f](https://github.com/yaad-index/personal-agent-orchestrator/commit/b57197fc0ee87b36d67120bdd02350810d039202))
* **codex:** retain the verified native conversation for replay ([#752](https://github.com/yaad-index/personal-agent-orchestrator/issues/752)) ([24c173f](https://github.com/yaad-index/personal-agent-orchestrator/commit/24c173f0a74ff560abc0f7675ba537e15591a85e))
* **codex:** reuse one native ChatGPT login across configured agents ([#773](https://github.com/yaad-index/personal-agent-orchestrator/issues/773)) ([518f4b6](https://github.com/yaad-index/personal-agent-orchestrator/commit/518f4b6ceb2b66cdb133910e17a58df6082c3f52))
* **codex:** verify effective settings for managed writable workers ([#742](https://github.com/yaad-index/personal-agent-orchestrator/issues/742)) ([183e977](https://github.com/yaad-index/personal-agent-orchestrator/commit/183e977285be60331a861ee7b3112004417a79e2))
* **codex:** verify managed worker history against the primary rollout ([#737](https://github.com/yaad-index/personal-agent-orchestrator/issues/737)) ([66c4eee](https://github.com/yaad-index/personal-agent-orchestrator/commit/66c4eeeb23c6e3c8d5430227c7467c062a186954))
* **codex:** verify the managed writer holds its exclusive lease ([#744](https://github.com/yaad-index/personal-agent-orchestrator/issues/744)) ([a257769](https://github.com/yaad-index/personal-agent-orchestrator/commit/a257769ad496121e42700a7f5fdd7255f300570e))
* **codex:** verify the native worker process before gate inspection ([#731](https://github.com/yaad-index/personal-agent-orchestrator/issues/731)) ([e8108e6](https://github.com/yaad-index/personal-agent-orchestrator/commit/e8108e6ecb4cdab177056d19784b1c4df181bf50))
* **config:** a live configuration and a whole-or-nothing reload ([#507](https://github.com/yaad-index/personal-agent-orchestrator/issues/507), slice 1) ([#764](https://github.com/yaad-index/personal-agent-orchestrator/issues/764)) ([6e0a797](https://github.com/yaad-index/personal-agent-orchestrator/commit/6e0a7974759efd2141466e4cb3df268763052caf))
* **confine:** mount a read-only policy without changing the host ([#720](https://github.com/yaad-index/personal-agent-orchestrator/issues/720)) ([2959cd9](https://github.com/yaad-index/personal-agent-orchestrator/commit/2959cd923e3008ffd181b6adf1837b3fd6ea30a0))
* **daemon:** mount and verify managed policy for provisioned agents ([#779](https://github.com/yaad-index/personal-agent-orchestrator/issues/779)) ([2a29718](https://github.com/yaad-index/personal-agent-orchestrator/commit/2a29718270a977aaea8c4b521f31aefd96648d33))
* **daemon:** mount driver settings over recipe sources ([#718](https://github.com/yaad-index/personal-agent-orchestrator/issues/718)) ([e419045](https://github.com/yaad-index/personal-agent-orchestrator/commit/e419045af6364279836b52caf8824ef8aa04f561))
* **files:** an agent sends its own files to its user (ADR-0118, part 2) ([#755](https://github.com/yaad-index/personal-agent-orchestrator/issues/755)) ([05b7d7c](https://github.com/yaad-index/personal-agent-orchestrator/commit/05b7d7cffb08ed2a51cadb48922d56edf6988f46))
* **files:** outbound file limits and a channel's file capability (ADR-0118, part 1) ([#750](https://github.com/yaad-index/personal-agent-orchestrator/issues/750)) ([0c4cfbd](https://github.com/yaad-index/personal-agent-orchestrator/commit/0c4cfbd64f4981fdcceed66ce0817ade476e8773))
* **gate:** the gate's settings come from the configuration in effect ([#507](https://github.com/yaad-index/personal-agent-orchestrator/issues/507), slice 2) ([#765](https://github.com/yaad-index/personal-agent-orchestrator/issues/765)) ([c732281](https://github.com/yaad-index/personal-agent-orchestrator/commit/c73228189c7d91fc2e5e54464e4058febbab4595))
* **tags:** the tags' readers read the configuration in effect ([#507](https://github.com/yaad-index/personal-agent-orchestrator/issues/507), slice 3) ([#766](https://github.com/yaad-index/personal-agent-orchestrator/issues/766)) ([a9b77df](https://github.com/yaad-index/personal-agent-orchestrator/commit/a9b77df72f4cf210ddc6d16e858bd74ddf427f72))
* **task:** a question parks a trigger's task; an unresponsive one-off gives it back ([#777](https://github.com/yaad-index/personal-agent-orchestrator/issues/777)) ([f197537](https://github.com/yaad-index/personal-agent-orchestrator/commit/f19753706df19811ae1c1fa0795cbb0f0f015810))
* **tools:** an agent's built-in tools may be all off or kept to a list (ADR-0119, part 1) ([#758](https://github.com/yaad-index/personal-agent-orchestrator/issues/758)) ([da6238a](https://github.com/yaad-index/personal-agent-orchestrator/commit/da6238ae19e24d6707820e1eb7b094b6e4fc5476))
* **ui:** show an agent's built-in tools and what turned the rest off (ADR-0119, part 2) ([#759](https://github.com/yaad-index/personal-agent-orchestrator/issues/759)) ([9eb8840](https://github.com/yaad-index/personal-agent-orchestrator/commit/9eb8840108f6c883d6d86c3a00bc399749f7f44f))


### Bug Fixes

* **agents:** recheck assigned homes before reusing live sessions ([#740](https://github.com/yaad-index/personal-agent-orchestrator/issues/740)) ([10e8a4c](https://github.com/yaad-index/personal-agent-orchestrator/commit/10e8a4c8b4b2cf9db1642a51ef14c66d0d35167b))
* **budget:** bound dispatch after a terminal Codex usage limit ([#743](https://github.com/yaad-index/personal-agent-orchestrator/issues/743)) ([86fcf97](https://github.com/yaad-index/personal-agent-orchestrator/commit/86fcf975f9d3dbaca5c7d996f5d17adb783161f4))
* **budget:** pause gated dispatch after a terminal Codex rate limit ([#781](https://github.com/yaad-index/personal-agent-orchestrator/issues/781)) ([a4b70ac](https://github.com/yaad-index/personal-agent-orchestrator/commit/a4b70ac9d923f378c5b7a3c6a847751181006bea))
* **budget:** surface incompatible Codex allowance windows before dispatch ([#741](https://github.com/yaad-index/personal-agent-orchestrator/issues/741)) ([a5c10f2](https://github.com/yaad-index/personal-agent-orchestrator/commit/a5c10f2def401110f6e79807eb4383a1e6cd72eb))
* **cli:** attach to the original agent pane after tmux focus changes ([#749](https://github.com/yaad-index/personal-agent-orchestrator/issues/749)) ([14921c2](https://github.com/yaad-index/personal-agent-orchestrator/commit/14921c2ccfa9af4d89c630d7749dd0232bffa165))
* **codex:** bind new workspace claims to the PAO user ([#724](https://github.com/yaad-index/personal-agent-orchestrator/issues/724)) ([c4d36b5](https://github.com/yaad-index/personal-agent-orchestrator/commit/c4d36b5315a93ed0ba50bb116b569036a2302912))
* **codex:** notify the agent owner when a turn ends in error ([#711](https://github.com/yaad-index/personal-agent-orchestrator/issues/711)) ([81e843f](https://github.com/yaad-index/personal-agent-orchestrator/commit/81e843fcb544bba9342b79e0f8f74f75d3ad4b64))
* **codex:** recheck native session records across daemon restarts ([#753](https://github.com/yaad-index/personal-agent-orchestrator/issues/753)) ([b529cc7](https://github.com/yaad-index/personal-agent-orchestrator/commit/b529cc75f99a571d7d1c551fb9a4f02682f67337))
* **codex:** refuse delivery and adoption with ambiguous transcripts ([#738](https://github.com/yaad-index/personal-agent-orchestrator/issues/738)) ([541aa10](https://github.com/yaad-index/personal-agent-orchestrator/commit/541aa103fd56482dbe481774b5aeeb1e1af04c8d))
* **codex:** verify rollout identity and skip child conversations ([#716](https://github.com/yaad-index/personal-agent-orchestrator/issues/716)) ([5574c05](https://github.com/yaad-index/personal-agent-orchestrator/commit/5574c050c80e83b8ee278a36eaffa359ee05ffd9))
* **codex:** verify the configured gate before accepting a session ([#715](https://github.com/yaad-index/personal-agent-orchestrator/issues/715)) ([b670a15](https://github.com/yaad-index/personal-agent-orchestrator/commit/b670a15de09f5c390c201c341d057482b39107ae))
* **control:** recheck backend readiness before pasting messages ([#722](https://github.com/yaad-index/personal-agent-orchestrator/issues/722)) ([63a74cc](https://github.com/yaad-index/personal-agent-orchestrator/commit/63a74cc7f7f0b9cde9e63571965efd845334e1d1))
* **daemon:** keep the selected transcript for metering and context recovery ([#756](https://github.com/yaad-index/personal-agent-orchestrator/issues/756)) ([3365cbc](https://github.com/yaad-index/personal-agent-orchestrator/commit/3365cbcc8d589691178f8efe9a448e9b93a09a7f))
* **daemon:** notify operators when a login problem leaves an agent stopped ([#782](https://github.com/yaad-index/personal-agent-orchestrator/issues/782)) ([6a50c9e](https://github.com/yaad-index/personal-agent-orchestrator/commit/6a50c9e391aa10fa421a32906fa8fb7c0512df91))
* **daemon:** read a transcript's backlog with its format's own reader ([#784](https://github.com/yaad-index/personal-agent-orchestrator/issues/784)) ([659e4c7](https://github.com/yaad-index/personal-agent-orchestrator/commit/659e4c7da3d55e3727bc7ebf888a937644fb4bc7)), refs [#760](https://github.com/yaad-index/personal-agent-orchestrator/issues/760)
* **daemon:** refuse to reassign a surviving agent session ([#710](https://github.com/yaad-index/personal-agent-orchestrator/issues/710)) ([5027889](https://github.com/yaad-index/personal-agent-orchestrator/commit/5027889b320808bc19b8d5239a8754a204865eaf))
* **files:** refuse a named pipe in copy_file without waiting ([#786](https://github.com/yaad-index/personal-agent-orchestrator/issues/786)) ([4d36e35](https://github.com/yaad-index/personal-agent-orchestrator/commit/4d36e35d3f58daaf26dd8c19aba1a94fd5363c2b))
* **gate:** scan an unresolved shell line's command text, not its JSON ([#762](https://github.com/yaad-index/personal-agent-orchestrator/issues/762)) ([49486b8](https://github.com/yaad-index/personal-agent-orchestrator/commit/49486b82505eeee7751ebc868969d37d1cc5901c))
* **recipe:** give each temporary agent its own built-in tool lists ([#776](https://github.com/yaad-index/personal-agent-orchestrator/issues/776)) ([424efcd](https://github.com/yaad-index/personal-agent-orchestrator/commit/424efcdc9141a48713f9bbaa6bf2173c2c0dccc5))
* **streams:** keep resumed and replayed output with the original viewer ([#780](https://github.com/yaad-index/personal-agent-orchestrator/issues/780)) ([916cc4f](https://github.com/yaad-index/personal-agent-orchestrator/commit/916cc4f1ef4b6561eb9d3d5ebe3462090f692286))
* **tasks:** log interrupted turns on the matching running task ([#727](https://github.com/yaad-index/personal-agent-orchestrator/issues/727)) ([2e51238](https://github.com/yaad-index/personal-agent-orchestrator/commit/2e51238e7db6f7dc9f0997dc37cf6d0ca0a6fd67))
* **tasks:** recover missed turn failures when adopting a running agent ([#770](https://github.com/yaad-index/personal-agent-orchestrator/issues/770)) ([5edd72d](https://github.com/yaad-index/personal-agent-orchestrator/commit/5edd72d0fc92734d18e8a0238b9bb62ca6db4af3))
* **temp:** validate the resolved profile before reclaiming a workdir ([#769](https://github.com/yaad-index/personal-agent-orchestrator/issues/769)) ([8890af3](https://github.com/yaad-index/personal-agent-orchestrator/commit/8890af336fda77131740033daadda4a33e824849)), refs [#602](https://github.com/yaad-index/personal-agent-orchestrator/issues/602)
* **tmux:** keep agent input on the original pane across focus changes ([#748](https://github.com/yaad-index/personal-agent-orchestrator/issues/748)) ([6c78f41](https://github.com/yaad-index/personal-agent-orchestrator/commit/6c78f41100699cbd0993ee15f24cf2eea75b67fa))

## [0.19.1](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.19.0...pao-v0.19.1) (2026-12-22)


### Bug Fixes

* **ui:** mark only a task's one-off as temporary ([#687](https://github.com/yaad-index/personal-agent-orchestrator/issues/687)) ([95ff1aa](https://github.com/yaad-index/personal-agent-orchestrator/commit/95ff1aafc38a8d556283ce8736e66233dfe0496d)), refs [#569](https://github.com/yaad-index/personal-agent-orchestrator/issues/569)

## [0.19.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.18.1...pao-v0.19.0) (2026-12-22)


### Features

* **codex:** allow gated patches in configured workspaces ([#639](https://github.com/yaad-index/personal-agent-orchestrator/issues/639)) ([206c5b4](https://github.com/yaad-index/personal-agent-orchestrator/commit/206c5b4f86149a081198f8af12497a2b07f212b1))
* **codex:** gate workspace build and test commands ([#641](https://github.com/yaad-index/personal-agent-orchestrator/issues/641)) ([f8dd4c1](https://github.com/yaad-index/personal-agent-orchestrator/commit/f8dd4c1c9c59e97b5e3228382cc041b3ede86839))
* **codex:** honor native tool exclusions on configured agents ([#658](https://github.com/yaad-index/personal-agent-orchestrator/issues/658)) ([be888b5](https://github.com/yaad-index/personal-agent-orchestrator/commit/be888b53128f9c56fbeae08cc2c8ad6a9ccfde02))
* **codex:** let PAO authorize its own MCP tools in unattended sessions ([#654](https://github.com/yaad-index/personal-agent-orchestrator/issues/654)) ([7823afa](https://github.com/yaad-index/personal-agent-orchestrator/commit/7823afa0ff1d4674598eb78facb7e44b698b99b6))
* **codex:** support gated read-only commands for tag skills ([#643](https://github.com/yaad-index/personal-agent-orchestrator/issues/643)) ([b1cdb58](https://github.com/yaad-index/personal-agent-orchestrator/commit/b1cdb58f93bf3d24ed78f6de921e01ea5333bac5))
* **codex:** support weekly-only subscription budgets ([#671](https://github.com/yaad-index/personal-agent-orchestrator/issues/671)) ([8080d4f](https://github.com/yaad-index/personal-agent-orchestrator/commit/8080d4fea282c1f2c18a2d41519b76be2cab02b0))
* **egress:** pass outbound traffic by default and bind SSH signing to tagged destinations ([#670](https://github.com/yaad-index/personal-agent-orchestrator/issues/670)) ([b19a3b6](https://github.com/yaad-index/personal-agent-orchestrator/commit/b19a3b6b43678ef4d5df901ea3f18ba33d4ba670))


### Bug Fixes

* **budget:** preserve unknown allowance retry limits across restart ([#666](https://github.com/yaad-index/personal-agent-orchestrator/issues/666)) ([2314103](https://github.com/yaad-index/personal-agent-orchestrator/commit/2314103370c62d67cb0ea5e8213f23a91983097e))
* **budget:** respect reported exhaustion until the window resets ([#668](https://github.com/yaad-index/personal-agent-orchestrator/issues/668)) ([0520d37](https://github.com/yaad-index/personal-agent-orchestrator/commit/0520d37e0e3958c69e77a4be907db3abb93cc6d6))
* **codex:** keep writable workdirs separate from private session state ([#675](https://github.com/yaad-index/personal-agent-orchestrator/issues/675)) ([692fae3](https://github.com/yaad-index/personal-agent-orchestrator/commit/692fae31ee2eaf42edac04d2785cbaa5e5912e0a))
* **codex:** let unattended configured agents report assigned tasks ([#652](https://github.com/yaad-index/personal-agent-orchestrator/issues/652)) ([1b1055a](https://github.com/yaad-index/personal-agent-orchestrator/commit/1b1055a54bdf2830fde0d6ee1e8395c30d9c1b98))
* **codex:** mirror only text from structured tool results ([#692](https://github.com/yaad-index/personal-agent-orchestrator/issues/692)) ([52fcaea](https://github.com/yaad-index/personal-agent-orchestrator/commit/52fcaea4a0f33082aa60d18b7d405c2a10525a2f))
* **codex:** replay conversations across MCP tool discovery ([#650](https://github.com/yaad-index/personal-agent-orchestrator/issues/650)) ([db51183](https://github.com/yaad-index/personal-agent-orchestrator/commit/db51183476b9875fc0a4feb9c99b02a3b5b17ab4))
* **codex:** run home-installed npm binaries under confinement ([#678](https://github.com/yaad-index/personal-agent-orchestrator/issues/678)) ([4f774e7](https://github.com/yaad-index/personal-agent-orchestrator/commit/4f774e7c5e102f53744d548e45bd77234f61905c))
* **codex:** treat usage over 100 percent as exhausted ([#690](https://github.com/yaad-index/personal-agent-orchestrator/issues/690)) ([659ec97](https://github.com/yaad-index/personal-agent-orchestrator/commit/659ec973b66dc63fdbfd545dec14ae6e2c7a5f38))
* **compact:** retain backend completion between usage polls ([#663](https://github.com/yaad-index/personal-agent-orchestrator/issues/663)) ([3d8cd82](https://github.com/yaad-index/personal-agent-orchestrator/commit/3d8cd82f260b3aa57f1bda92f69c6f39c8b5be36))
* **recipe:** mark provisioned workdirs before backend validation ([#633](https://github.com/yaad-index/personal-agent-orchestrator/issues/633)) ([5983a3e](https://github.com/yaad-index/personal-agent-orchestrator/commit/5983a3e568424dced48499c1210882132ce8f241))
* **recipes:** leave out a broken recipe file instead of hiding every recipe ([#686](https://github.com/yaad-index/personal-agent-orchestrator/issues/686)) ([19a37d5](https://github.com/yaad-index/personal-agent-orchestrator/commit/19a37d5bf902fe09253ebaa47cb22db992ce07f2))
* **task:** recheck one-off grants before delivering the brief ([#647](https://github.com/yaad-index/personal-agent-orchestrator/issues/647)) ([5a3db12](https://github.com/yaad-index/personal-agent-orchestrator/commit/5a3db12e9f2ac5afda5aabb15210a84dfb43e096))
* **ui:** retain backend sign-in guidance on agent cards ([#682](https://github.com/yaad-index/personal-agent-orchestrator/issues/682)) ([f765168](https://github.com/yaad-index/personal-agent-orchestrator/commit/f7651682d7ac9d90a38b77ea4718a509575fab1b))

## [0.18.1](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.18.0...pao-v0.18.1) (2026-12-22)


### Bug Fixes

* **egress:** judge an injected variable shared by two secrets per agent ([#619](https://github.com/yaad-index/personal-agent-orchestrator/issues/619)) ([e66d9be](https://github.com/yaad-index/personal-agent-orchestrator/commit/e66d9beb6060ada157fd6094b7f5d85784dce47f)), refs [#617](https://github.com/yaad-index/personal-agent-orchestrator/issues/617)

## [0.18.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.17.0...pao-v0.18.0) (2026-12-21)


### Features

* **accounts:** bind Codex subscription agents to named ChatGPT workspaces ([#593](https://github.com/yaad-index/personal-agent-orchestrator/issues/593)) ([09618ff](https://github.com/yaad-index/personal-agent-orchestrator/commit/09618ff59b906718d8ded5869a1070c3da2f9045)), refs [#589](https://github.com/yaad-index/personal-agent-orchestrator/issues/589)
* **backend:** add the Codex CLI runtime adapter and rollout reader ([#583](https://github.com/yaad-index/personal-agent-orchestrator/issues/583)) ([19f08f1](https://github.com/yaad-index/personal-agent-orchestrator/commit/19f08f12a540efe051c60e64569eb31f184544e2)), refs [#573](https://github.com/yaad-index/personal-agent-orchestrator/issues/573)
* **backend:** enable Codex profiles alongside Claude Code ([#584](https://github.com/yaad-index/personal-agent-orchestrator/issues/584)) ([edb9862](https://github.com/yaad-index/personal-agent-orchestrator/commit/edb9862388843fd4dd16c1bccfa51d29db5d62e6))
* **codex:** report native subscription limits and login problems ([#594](https://github.com/yaad-index/personal-agent-orchestrator/issues/594)) ([358f6ae](https://github.com/yaad-index/personal-agent-orchestrator/commit/358f6ae1888c058b663abd93beb17f6a44479032))
* **codex:** support native ChatGPT subscription sign-in per configured agent ([#592](https://github.com/yaad-index/personal-agent-orchestrator/issues/592)) ([38dcdb8](https://github.com/yaad-index/personal-agent-orchestrator/commit/38dcdb8c62d97174b38e96d302c45139744edd72)), refs [#588](https://github.com/yaad-index/personal-agent-orchestrator/issues/588)
* **core:** define the agent runtime over the control plane and transcript followers ([#579](https://github.com/yaad-index/personal-agent-orchestrator/issues/579)) ([00953aa](https://github.com/yaad-index/personal-agent-orchestrator/commit/00953aa7007b5077ad568d4d926b1d3309c9e629))
* **skills:** an agent's instructions file lists its mounted folders ([#566](https://github.com/yaad-index/personal-agent-orchestrator/issues/566)) ([9743ff4](https://github.com/yaad-index/personal-agent-orchestrator/commit/9743ff47f665a49349c695b5ed30516446b36faf))


### Dependencies

* bump the go-minor-patch group with 4 updates ([#568](https://github.com/yaad-index/personal-agent-orchestrator/issues/568)) ([1c8246e](https://github.com/yaad-index/personal-agent-orchestrator/commit/1c8246ea6fe2a7e74f6b50e10a0505bd2469196e))

## [0.17.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.16.0...pao-v0.17.0) (2026-12-21)


### Features

* **mounts:** a tag's folder is mounted inside the agent's home ([#562](https://github.com/yaad-index/personal-agent-orchestrator/issues/562)) ([88429b8](https://github.com/yaad-index/personal-agent-orchestrator/commit/88429b86558d459038119be2477777a9153ba6ff))

## [0.16.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.15.2...pao-v0.16.0) (2026-12-21)


### Features

* **temp:** an agent the operator launched has stop, restart and collect, and outlives a restart stopped ([#560](https://github.com/yaad-index/personal-agent-orchestrator/issues/560)) ([64775cf](https://github.com/yaad-index/personal-agent-orchestrator/commit/64775cf1cbb76e7ca6ebb697803015072d90f590))

## [0.15.2](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.15.1...pao-v0.15.2) (2026-12-20)


### Bug Fixes

* **channel:** every message pao sends a person is marked as pao's ([#539](https://github.com/yaad-index/personal-agent-orchestrator/issues/539)) ([871752a](https://github.com/yaad-index/personal-agent-orchestrator/commit/871752aff01847fab99ef1e44a793d4c4b3ce41a))
* **daemon:** an agent adopted across a restart is flagged until its link is new ([#545](https://github.com/yaad-index/personal-agent-orchestrator/issues/545)) ([637762e](https://github.com/yaad-index/personal-agent-orchestrator/commit/637762eb6cb510738e5f9131d6cd8d9fa1e3e8f0))
* **media:** a file refused for size is told to its sender ([#541](https://github.com/yaad-index/personal-agent-orchestrator/issues/541)) ([f106e32](https://github.com/yaad-index/personal-agent-orchestrator/commit/f106e32961a965c382d346aee69f49dcaeb708ce))
* **ui:** channels show the agents that answer on them, and agents their channels ([#540](https://github.com/yaad-index/personal-agent-orchestrator/issues/540)) ([1f62b7d](https://github.com/yaad-index/personal-agent-orchestrator/commit/1f62b7d01877d150b8dd5d2b0d000c07ffbc7974))
* **ui:** editing a trigger keeps its task's attachments ([#536](https://github.com/yaad-index/personal-agent-orchestrator/issues/536)) ([031b9a1](https://github.com/yaad-index/personal-agent-orchestrator/commit/031b9a19aa91062d0e1c34282bacd403434bd344))

## [0.15.1](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.15.0...pao-v0.15.1) (2026-12-20)


### Bug Fixes

* **backend:** isolate skills by what loads, keep slash commands (ADR-0117) ([#516](https://github.com/yaad-index/personal-agent-orchestrator/issues/516)) ([fa5f266](https://github.com/yaad-index/personal-agent-orchestrator/commit/fa5f2661fb289c5fd68e696bb82dee4a4811f5a4))
* **claudecode:** answer the workspace-trust question on every start ([#546](https://github.com/yaad-index/personal-agent-orchestrator/issues/546)) ([e3b0884](https://github.com/yaad-index/personal-agent-orchestrator/commit/e3b08847f52a7760be83ea09763bf8735cde5ff3))
* **trigger:** a firing always makes its task; one runs at a time ([#547](https://github.com/yaad-index/personal-agent-orchestrator/issues/547)) ([2457f15](https://github.com/yaad-index/personal-agent-orchestrator/commit/2457f1525707f420b48c79ba21cba5de81a5d184))

## [0.15.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.14.0...pao-v0.15.0) (2026-12-20)


### Features

* **config:** a mount tag may hold the agent's memory folder (ADR-0116) ([#506](https://github.com/yaad-index/personal-agent-orchestrator/issues/506)) ([5d9f37e](https://github.com/yaad-index/personal-agent-orchestrator/commit/5d9f37eac55a5ac13f0eaf607a21048d0cf2ed23))
* **gate:** the shipped yellow groups say what allowing them does ([#502](https://github.com/yaad-index/personal-agent-orchestrator/issues/502)) ([a59c64a](https://github.com/yaad-index/personal-agent-orchestrator/commit/a59c64a24c9b9fe986c63d5d701de7062a4112f3))
* **task:** a task may be a draft, promoted to run (ADR-0115) ([#505](https://github.com/yaad-index/personal-agent-orchestrator/issues/505)) ([d27e649](https://github.com/yaad-index/personal-agent-orchestrator/commit/d27e6493e9da7753d4d8ced9e395a519d9f1dc73))

## [0.14.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.13.0...pao-v0.14.0) (2026-12-20)


### Features

* **gate:** a tag carries danger groups with descriptions (ADR-0114) ([#500](https://github.com/yaad-index/personal-agent-orchestrator/issues/500)) ([6d63c90](https://github.com/yaad-index/personal-agent-orchestrator/commit/6d63c90ee6ed56505cb7984fed1a84f70a182f49))
* **ui:** show a tag's folder mounts where its grants are shown ([#497](https://github.com/yaad-index/personal-agent-orchestrator/issues/497)) ([3eeeda9](https://github.com/yaad-index/personal-agent-orchestrator/commit/3eeeda9f2d980e9da98d6c0d28fd7a346fb3bc30))

## [0.13.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.12.0...pao-v0.13.0) (2026-12-19)


### Features

* **tags:** a tag carries folders, mounted into the confined agents that hold it (ADR-0112) ([#489](https://github.com/yaad-index/personal-agent-orchestrator/issues/489)) ([e007f2a](https://github.com/yaad-index/personal-agent-orchestrator/commit/e007f2a78aa4c3c7c17b05351c640e36ca354260))
* **tasks:** a task carries a priority, and the config says which ones the budget holds back (ADR-0113) ([#494](https://github.com/yaad-index/personal-agent-orchestrator/issues/494)) ([e4674f0](https://github.com/yaad-index/personal-agent-orchestrator/commit/e4674f036cd9c856cc5036890245ab1bd71b1a61))


### Bug Fixes

* **tags:** a mount claim names the same holder every time ([#493](https://github.com/yaad-index/personal-agent-orchestrator/issues/493)) ([53827cd](https://github.com/yaad-index/personal-agent-orchestrator/commit/53827cd739cd648700fb5f61360c8adbd0078d07))
* **tasks:** the node waits for dispatch to end before it stops ([#495](https://github.com/yaad-index/personal-agent-orchestrator/issues/495)) ([11e5408](https://github.com/yaad-index/personal-agent-orchestrator/commit/11e54080c9a4d38170efc8a5152b004b643da72f))

## [0.12.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.11.0...pao-v0.12.0) (2026-12-19)


### Features

* a secret's tag is its access, for every agent (ADR-0109) ([#472](https://github.com/yaad-index/personal-agent-orchestrator/issues/472)) ([e8727f6](https://github.com/yaad-index/personal-agent-orchestrator/commit/e8727f6c6c004ed45154d06ab54436846ce0fad9))
* **auth:** a Claude subscription's long-lived login token, delivered direct or at the proxy (ADR-0111) ([#487](https://github.com/yaad-index/personal-agent-orchestrator/issues/487)) ([fe6e87d](https://github.com/yaad-index/personal-agent-orchestrator/commit/fe6e87dc1065571d1bd01d77dde2636643b76282))
* **budget:** a subscription's budget is read from a pao-owned status line (ADR-0110) ([#483](https://github.com/yaad-index/personal-agent-orchestrator/issues/483)) ([01c569e](https://github.com/yaad-index/personal-agent-orchestrator/commit/01c569ee95c210ac5550e608caeff9db749bc547))
* **budget:** the operator may override an unreadable account's budget for a while (ADR-0108) ([#473](https://github.com/yaad-index/personal-agent-orchestrator/issues/473)) ([08d8a5b](https://github.com/yaad-index/personal-agent-orchestrator/commit/08d8a5bd293fe1ef8102049e57868932aae2c99c))
* **gate:** danger levels come from named groups the operator owns ([#464](https://github.com/yaad-index/personal-agent-orchestrator/issues/464)) ([e773ff9](https://github.com/yaad-index/personal-agent-orchestrator/commit/e773ff91f39623f95d79dd967e9fdb50863379fa))
* **task:** a one-off starts only from a recipe carrying the task's tags ([#467](https://github.com/yaad-index/personal-agent-orchestrator/issues/467)) ([cfc7bd0](https://github.com/yaad-index/personal-agent-orchestrator/commit/cfc7bd0795ab76edc7cb92d361571438beb3fd70))
* **task:** a secret with tags is named only by a task carrying one of them ([#462](https://github.com/yaad-index/personal-agent-orchestrator/issues/462)) ([79a786c](https://github.com/yaad-index/personal-agent-orchestrator/commit/79a786ce7ac7ecf6c71e4b589eb36d8b863d63a6))


### Bug Fixes

* **config:** config check checks the recipes ([#465](https://github.com/yaad-index/personal-agent-orchestrator/issues/465)) ([d692743](https://github.com/yaad-index/personal-agent-orchestrator/commit/d692743ffb4487069d6e3df204a58df04474dfe5))

## [0.11.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.10.0...pao-v0.11.0) (2026-12-17)


### Features

* **egress:** a confined agent's own ssh reaches the hosts its tags name (ADR-0104 points 5 and 6) ([#456](https://github.com/yaad-index/personal-agent-orchestrator/issues/456)) ([1747fdf](https://github.com/yaad-index/personal-agent-orchestrator/commit/1747fdf192c92cc6eacf069c41d7654568df912b)), closes [#414](https://github.com/yaad-index/personal-agent-orchestrator/issues/414)
* **gate:** an action carries a danger level and the mode gates by it (ADR-0105) ([#459](https://github.com/yaad-index/personal-agent-orchestrator/issues/459)) ([47def93](https://github.com/yaad-index/personal-agent-orchestrator/commit/47def9302708ac137579eee31a6968da666834d5))
* **gate:** skip mode, auto's deny-list, no privilege on this node (ADR-0104 slice 1) ([#454](https://github.com/yaad-index/personal-agent-orchestrator/issues/454)) ([2bf1743](https://github.com/yaad-index/personal-agent-orchestrator/commit/2bf1743af07655e3f1efdf16075c78e8ab4c152c)), closes [#414](https://github.com/yaad-index/personal-agent-orchestrator/issues/414)
* **gate:** what a line sends to another host that destroys it or raises privilege is asked, in every mode (ADR-0104 point 7) ([#455](https://github.com/yaad-index/personal-agent-orchestrator/issues/455)) ([9eeda6e](https://github.com/yaad-index/personal-agent-orchestrator/commit/9eeda6e166751950119d6199001e8adb08fe9897)), closes [#414](https://github.com/yaad-index/personal-agent-orchestrator/issues/414)
* **upstream:** an OAuth refresh-token credential pao renews (ADR-0102) ([#449](https://github.com/yaad-index/personal-agent-orchestrator/issues/449)) ([053949b](https://github.com/yaad-index/personal-agent-orchestrator/commit/053949ba4649d06833026c047be1420c423c8086))
* **upstream:** the operator answers an upstream's confirmation form (ADR-0103) ([#452](https://github.com/yaad-index/personal-agent-orchestrator/issues/452)) ([ad69052](https://github.com/yaad-index/personal-agent-orchestrator/commit/ad69052bffddf5721ad8304307a6bada8d400ed2))


### Bug Fixes

* **egress:** an agent's own ssh reads the node's ssh key through a resolver of its own ([#460](https://github.com/yaad-index/personal-agent-orchestrator/issues/460)) ([d5ca578](https://github.com/yaad-index/personal-agent-orchestrator/commit/d5ca578f63b29bbae7ecf6148afa78cc98da3cf8))
* **tmux:** a server exiting as its last session ends holds no session ([#457](https://github.com/yaad-index/personal-agent-orchestrator/issues/457)) ([2b55737](https://github.com/yaad-index/personal-agent-orchestrator/commit/2b557376b5311d4380cbb46071390b259d86bae8))

## [0.10.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.9.0...pao-v0.10.0) (2026-12-14)


### Features

* /pao browser sends the operator a fresh link to an agent's browser view, privately ([#446](https://github.com/yaad-index/personal-agent-orchestrator/issues/446)) ([2fadfd3](https://github.com/yaad-index/personal-agent-orchestrator/commit/2fadfd324e999435e174bf5d69ce6596c37c8104))
* a launch or a task checks out a ref of its recipe's repository ([#432](https://github.com/yaad-index/personal-agent-orchestrator/issues/432)) ([787a4e8](https://github.com/yaad-index/personal-agent-orchestrator/commit/787a4e8005dfb785d9d7a9161a6370b17066917a))
* a per-agent upstream gets a session per agent, named by a never-reused handle ([#442](https://github.com/yaad-index/personal-agent-orchestrator/issues/442)) ([374ed45](https://github.com/yaad-index/personal-agent-orchestrator/commit/374ed4523e19e2e134beb0004cf00186ab993e67)), closes [#441](https://github.com/yaad-index/personal-agent-orchestrator/issues/441)
* an agent in auto mode runs confined, with a default-deny view of pao's home (ADR-0097) ([#447](https://github.com/yaad-index/personal-agent-orchestrator/issues/447)) ([ea657c0](https://github.com/yaad-index/personal-agent-orchestrator/commit/ea657c04b6e874f50981f819ec41915f48ed05dd)), closes [#414](https://github.com/yaad-index/personal-agent-orchestrator/issues/414)
* **ui:** set an agent's permission mode, and launch in one (ADR-0094) ([#431](https://github.com/yaad-index/personal-agent-orchestrator/issues/431)) ([0478e83](https://github.com/yaad-index/personal-agent-orchestrator/commit/0478e83386ec2a7786fb8e79de51cbc36010261d)), closes [#428](https://github.com/yaad-index/personal-agent-orchestrator/issues/428)


### Bug Fixes

* **ui:** keep a long agent name readable on the Agents page ([#438](https://github.com/yaad-index/personal-agent-orchestrator/issues/438)) ([0b600b0](https://github.com/yaad-index/personal-agent-orchestrator/commit/0b600b01847b8414b189f275c5506c2a0c06f7c3))


### Dependencies

* bump github.com/klauspost/compress from 1.19.0 to 1.20.2 ([#433](https://github.com/yaad-index/personal-agent-orchestrator/issues/433)) ([51faed5](https://github.com/yaad-index/personal-agent-orchestrator/commit/51faed5935f004a930ebef40a50f832e6820495a))
* bump the go-minor-patch group with 4 updates ([#444](https://github.com/yaad-index/personal-agent-orchestrator/issues/444)) ([ea321e1](https://github.com/yaad-index/personal-agent-orchestrator/commit/ea321e130468955fc14facf0f34520f3f28607bc))

## [0.9.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.8.0...pao-v0.9.0) (2026-12-12)


### Features

* a harvest manager: the store as a tree, and the operator curates a harvest (ADR-0095) ([#419](https://github.com/yaad-index/personal-agent-orchestrator/issues/419)) ([efbe82e](https://github.com/yaad-index/personal-agent-orchestrator/commit/efbe82e7575ba2fae0c0c50a53e5b78e6d7b0704)), closes [#409](https://github.com/yaad-index/personal-agent-orchestrator/issues/409)
* a temporary agent outlives a pao restart (ADR-0093) ([#412](https://github.com/yaad-index/personal-agent-orchestrator/issues/412)) ([b940fd8](https://github.com/yaad-index/personal-agent-orchestrator/commit/b940fd865e2d0b26e6f977bddef6126126e058cd)), closes [#385](https://github.com/yaad-index/personal-agent-orchestrator/issues/385)
* an agent runs in a permission mode that sets the gate's default (ADR-0094) ([#415](https://github.com/yaad-index/personal-agent-orchestrator/issues/415)) ([c67e587](https://github.com/yaad-index/personal-agent-orchestrator/commit/c67e587fd10e8ffc79553d39bbeb8c10f7d7ccb2))
* launch an agent from any harvest (ADR-0096) ([#424](https://github.com/yaad-index/personal-agent-orchestrator/issues/424)) ([214b3a5](https://github.com/yaad-index/personal-agent-orchestrator/commit/214b3a54cc9a7c4f0e32e838c4e3c127395e8e7a)), closes [#409](https://github.com/yaad-index/personal-agent-orchestrator/issues/409)
* set an agent's permission mode from chat, the CLI and the API (ADR-0094) ([#428](https://github.com/yaad-index/personal-agent-orchestrator/issues/428)) ([8c25605](https://github.com/yaad-index/personal-agent-orchestrator/commit/8c2560580145e46c10856bb902b5bdf2e348f82f))
* **ui:** group the Approvals lists by capability, with a filter ([#417](https://github.com/yaad-index/personal-agent-orchestrator/issues/417)) ([b2810e2](https://github.com/yaad-index/personal-agent-orchestrator/commit/b2810e2872b60b89706cc6afc376f67473e9a1b9)), closes [#376](https://github.com/yaad-index/personal-agent-orchestrator/issues/376)


### Bug Fixes

* auto mode lets a temporary agent work in its own workdir ([#427](https://github.com/yaad-index/personal-agent-orchestrator/issues/427)) ([78a2529](https://github.com/yaad-index/personal-agent-orchestrator/commit/78a25294ce0ab41f2e4aca30d2d89a0579934e96))
* **harvest:** guard null tags so the list renders with untagged harvests ([#425](https://github.com/yaad-index/personal-agent-orchestrator/issues/425)) ([579c3c2](https://github.com/yaad-index/personal-agent-orchestrator/commit/579c3c204a37b114f4ce50234e3bd9934892ec6c))
* **harvest:** the operator reads a harvest that carries no tags ([#422](https://github.com/yaad-index/personal-agent-orchestrator/issues/422)) ([cc7f07f](https://github.com/yaad-index/personal-agent-orchestrator/commit/cc7f07f6a162412acc357ea43f055108b750f978)), closes [#421](https://github.com/yaad-index/personal-agent-orchestrator/issues/421)
* send an agent's long reply whole ([#410](https://github.com/yaad-index/personal-agent-orchestrator/issues/410)) ([014d5ea](https://github.com/yaad-index/personal-agent-orchestrator/commit/014d5ea02853f0e117c05940e2c53c97a1daf309))

## [0.8.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.7.0...pao-v0.8.0) (2026-12-09)


### Features

* a launch continues a harvest of its recipe (ADR-0089) ([#397](https://github.com/yaad-index/personal-agent-orchestrator/issues/397)) ([94a2780](https://github.com/yaad-index/personal-agent-orchestrator/commit/94a27806864bac2d500f081e3cd6dfd6328e8b64))
* an always remembers a command as widely as the operator chooses (ADR-0091) ([#404](https://github.com/yaad-index/personal-agent-orchestrator/issues/404)) ([744ce20](https://github.com/yaad-index/personal-agent-orchestrator/commit/744ce20e96b359a206e381fb4e9fcd312d6f9c7c))
* the operator may end an agent without collecting it (ADR-0092) ([#407](https://github.com/yaad-index/personal-agent-orchestrator/issues/407)) ([c98b961](https://github.com/yaad-index/personal-agent-orchestrator/commit/c98b961e8217093d805a5fb8aebfba58365593d7))
* what only reads runs unasked (ADR-0090) ([#403](https://github.com/yaad-index/personal-agent-orchestrator/issues/403)) ([b9b7751](https://github.com/yaad-index/personal-agent-orchestrator/commit/b9b775181b799f8448a2bd8a2eddd968e807fcd2))


### Bug Fixes

* a task's turn answers its owner, not the conversation that spoke last (ADR-0088) ([#396](https://github.com/yaad-index/personal-agent-orchestrator/issues/396)) ([d52ff25](https://github.com/yaad-index/personal-agent-orchestrator/commit/d52ff25c1121a0da5a7d9c0e821f874bb65e187d))

## [0.7.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.6.0...pao-v0.7.0) (2026-12-08)


### Features

* a channel is claimed by its owner in its conversation (ADR-0083) ([#384](https://github.com/yaad-index/personal-agent-orchestrator/issues/384)) ([e4017af](https://github.com/yaad-index/personal-agent-orchestrator/commit/e4017af43b62ea7d151e7b0933d6d02b297bedb3))
* a node starts with its owner as operator and manages its channels (ADR-0082) ([#382](https://github.com/yaad-index/personal-agent-orchestrator/issues/382)) ([5178196](https://github.com/yaad-index/personal-agent-orchestrator/commit/5178196a866ba62166b0ba9fb7a36ed0bd4297e7))
* a person is reached on one channel (ADR-0081) ([#378](https://github.com/yaad-index/personal-agent-orchestrator/issues/378)) ([34a51f3](https://github.com/yaad-index/personal-agent-orchestrator/commit/34a51f34c998fc33e168b6024708711757c653a2))
* a temporary agent answers on the channel it is launched onto (ADR-0079) ([#369](https://github.com/yaad-index/personal-agent-orchestrator/issues/369)) ([8ac367e](https://github.com/yaad-index/personal-agent-orchestrator/commit/8ac367eed75a3794c6896992f9c10677a0e58d70))
* an agent owns its inbox, and copies, moves and removes its own files (ADR-0086) ([#390](https://github.com/yaad-index/personal-agent-orchestrator/issues/390)) ([9c7222a](https://github.com/yaad-index/personal-agent-orchestrator/commit/9c7222a3b01fe5d46072958e18c1feb9129abe90))
* an agent owns the files of its working directory (ADR-0085) ([#389](https://github.com/yaad-index/personal-agent-orchestrator/issues/389)) ([d53a08b](https://github.com/yaad-index/personal-agent-orchestrator/commit/d53a08bfff6778c3d15cac217a7dea2ad4646fc4))
* every agent belongs to a user, and its launcher reaches it (ADR-0078) ([#367](https://github.com/yaad-index/personal-agent-orchestrator/issues/367)) ([b221b57](https://github.com/yaad-index/personal-agent-orchestrator/commit/b221b57d095d3d916da71feb2c4a4f8fcc6933ea))


### Bug Fixes

* a channel a launched agent took free is left with no agent once it is gone ([#375](https://github.com/yaad-index/personal-agent-orchestrator/issues/375)) ([fc850c4](https://github.com/yaad-index/personal-agent-orchestrator/commit/fc850c42a83c48884ed22162b9e630d967b746f7))
* media goes to any agent of the node, and a confined agent sees its own inbox (ADR-0080) ([#373](https://github.com/yaad-index/personal-agent-orchestrator/issues/373)) ([dac6942](https://github.com/yaad-index/personal-agent-orchestrator/commit/dac6942fdcfb7e6ef814fd4bf119b78d22ae14f5))
* pao ends what a restart left of a temporary agent (ADR-0084) ([#386](https://github.com/yaad-index/personal-agent-orchestrator/issues/386)) ([c60c74d](https://github.com/yaad-index/personal-agent-orchestrator/commit/c60c74d27b99dc3db3d26a6256cd431fac835f82))
* what an agent says unprompted reaches each person once (ADR-0087) ([#393](https://github.com/yaad-index/personal-agent-orchestrator/issues/393)) ([74b8daa](https://github.com/yaad-index/personal-agent-orchestrator/commit/74b8daa9543b020317cdaf820f0b2bfe3a904b1d))

## [0.6.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.5.0...pao-v0.6.0) (2026-12-08)


### Features

* **ui:** agents as short cards with tag chips, and one tag dialog ([#357](https://github.com/yaad-index/personal-agent-orchestrator/issues/357)) ([c0ca88f](https://github.com/yaad-index/personal-agent-orchestrator/commit/c0ca88f4b11240b876e3f28d0a267aa73b0268ee))
* **ui:** Conversations in three tabs, with short cards and tag chips ([#360](https://github.com/yaad-index/personal-agent-orchestrator/issues/360)) ([97b8b1a](https://github.com/yaad-index/personal-agent-orchestrator/commit/97b8b1a5ba75dcc8c8172a12d9021d1758445b05))
* **ui:** Output routing in two tabs, one line per binding ([#363](https://github.com/yaad-index/personal-agent-orchestrator/issues/363)) ([edf4b9a](https://github.com/yaad-index/personal-agent-orchestrator/commit/edf4b9aeb5677952afa0cd10c59dddc75d2f09c6))
* **ui:** People in three tabs, with tag chips and every detail folded ([#358](https://github.com/yaad-index/personal-agent-orchestrator/issues/358)) ([6b4b00a](https://github.com/yaad-index/personal-agent-orchestrator/commit/6b4b00a6892a796fe8c41b8ca9711090e1fe0223))
* **ui:** Tasks in three tabs, with short cards and tag chips ([#361](https://github.com/yaad-index/personal-agent-orchestrator/issues/361)) ([9d36bed](https://github.com/yaad-index/personal-agent-orchestrator/commit/9d36bed171e77fa2beb0adb8a0270b01f803a71e))


### Bug Fixes

* an approval remembered twice no longer stops the Approvals page ([#356](https://github.com/yaad-index/personal-agent-orchestrator/issues/356)) ([d53e3c0](https://github.com/yaad-index/personal-agent-orchestrator/commit/d53e3c08e79694aee77cd195ed7f3954dafac7a6))
* **ui:** drop design-record citations from operator-facing text ([#364](https://github.com/yaad-index/personal-agent-orchestrator/issues/364)) ([6789373](https://github.com/yaad-index/personal-agent-orchestrator/commit/67893736ff6cf85ed3b8ac2fa94c2a8fdd44d109))
* **ui:** Refresh on Tasks again, and drop an unused value on Conversations ([#362](https://github.com/yaad-index/personal-agent-orchestrator/issues/362)) ([ae5f325](https://github.com/yaad-index/personal-agent-orchestrator/commit/ae5f325d6a947620ad2a93d0c3527120709baf3a))


### Dependencies

* bump the go-minor-patch group across 1 directory with 4 updates ([#344](https://github.com/yaad-index/personal-agent-orchestrator/issues/344)) ([47d2080](https://github.com/yaad-index/personal-agent-orchestrator/commit/47d2080fed0e9c72558eacc5cbeefd9ebdf67d75))

## [0.5.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.4.0...pao-v0.5.0) (2026-12-07)


### ⚠ BREAKING CHANGES

* **exec:** one exec tool takes the host; a tag names its hosts (ADR-0074) ([#346](https://github.com/yaad-index/personal-agent-orchestrator/issues/346))

### Features

* **api:** list every deny and ask rule, and a tag's exec block ([#349](https://github.com/yaad-index/personal-agent-orchestrator/issues/349)) ([24ad7e1](https://github.com/yaad-index/personal-agent-orchestrator/commit/24ad7e1a4b6930fcebb68db9cfb8933ac69bffb7))
* **exec:** one exec tool takes the host; a tag names its hosts (ADR-0074) ([#346](https://github.com/yaad-index/personal-agent-orchestrator/issues/346)) ([7b64f9e](https://github.com/yaad-index/personal-agent-orchestrator/commit/7b64f9e75e49cec7a9d9d2f5e67134a250da6aa5))
* **ui:** a Conversations page that says whose each one is and who answers ([#351](https://github.com/yaad-index/personal-agent-orchestrator/issues/351)) ([8d3d686](https://github.com/yaad-index/personal-agent-orchestrator/commit/8d3d6867ad419fa36ecc0bd0059890e2625b12cd))
* **ui:** a People page that says who can do what ([#352](https://github.com/yaad-index/personal-agent-orchestrator/issues/352)) ([998036f](https://github.com/yaad-index/personal-agent-orchestrator/commit/998036f0da3de938c13aee3833876147f47d86eb))
* **ui:** a top bar by what a user does, and an Agents page that says what each can do ([#350](https://github.com/yaad-index/personal-agent-orchestrator/issues/350)) ([d3713e4](https://github.com/yaad-index/personal-agent-orchestrator/commit/d3713e499d8e629373cbcd6552072996faaa3ca1))
* **ui:** Tasks with what starts them, and Approvals with every rule ([#353](https://github.com/yaad-index/personal-agent-orchestrator/issues/353)) ([2cc36a7](https://github.com/yaad-index/personal-agent-orchestrator/commit/2cc36a78d3088310b4979d7922e8e5d0461659ac))
* **ui:** the task, trigger and live pages in plain words ([#354](https://github.com/yaad-index/personal-agent-orchestrator/issues/354)) ([2c01fe3](https://github.com/yaad-index/personal-agent-orchestrator/commit/2c01fe34ea8e2262cdc3d7ac709b06021307cc5c))

## [0.4.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.3.1...pao-v0.4.0) (2026-12-04)


### Features

* **budget:** tell the operator of an unreadable account only after five failed reads ([#342](https://github.com/yaad-index/personal-agent-orchestrator/issues/342)) ([7d653a3](https://github.com/yaad-index/personal-agent-orchestrator/commit/7d653a3ba7c9b8e5d11095315d9745dbff7e02d9)), closes [#341](https://github.com/yaad-index/personal-agent-orchestrator/issues/341)
* list the remembered approvals and take one back ([#339](https://github.com/yaad-index/personal-agent-orchestrator/issues/339)) ([47b7086](https://github.com/yaad-index/personal-agent-orchestrator/commit/47b7086eb8187a43dbd99d5ec903be242527e238))
* **ui:** an Access page for people, senders, invitations and grants ([#337](https://github.com/yaad-index/personal-agent-orchestrator/issues/337)) ([d9c2289](https://github.com/yaad-index/personal-agent-orchestrator/commit/d9c2289ff157df9777b125fe1a3ebd531955f2e0))
* **ui:** change an agent's tags, act on a task, spawn from a recipe's page ([#338](https://github.com/yaad-index/personal-agent-orchestrator/issues/338)) ([0894fe4](https://github.com/yaad-index/personal-agent-orchestrator/commit/0894fe4baa5d831b3dbf161a87d5afa0fe1248fa))

## [0.3.1](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.3.0...pao-v0.3.1) (2026-12-03)


### Bug Fixes

* **control:** do not ask about an answered menu still on screen ([#336](https://github.com/yaad-index/personal-agent-orchestrator/issues/336)) ([dd681b9](https://github.com/yaad-index/personal-agent-orchestrator/commit/dd681b9c839f83bfe96da66bd49d1eb432011944))
* **ui:** say what a task or trigger still needs instead of a dead Save ([#334](https://github.com/yaad-index/personal-agent-orchestrator/issues/334)) ([9968e5f](https://github.com/yaad-index/personal-agent-orchestrator/commit/9968e5fab33c832ad6bb363d509eaf8c74d433e5))

## [0.3.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.2.0...pao-v0.3.0) (2026-12-03)


### Features

* **ui:** save a task as a template, a Templates tab to fire them, and Duplicate ([#332](https://github.com/yaad-index/personal-agent-orchestrator/issues/332)) ([bc4763c](https://github.com/yaad-index/personal-agent-orchestrator/commit/bc4763c3e3bd66266b2ba4907381e89922f03a47))

## [0.2.0](https://github.com/yaad-index/personal-agent-orchestrator/compare/pao-v0.1.0...pao-v0.2.0) (2026-12-03)


### Features

* **access:** a subject gives only tags it holds, each on its own (ADR-0068 S2) ([#298](https://github.com/yaad-index/personal-agent-orchestrator/issues/298)) ([9137ab7](https://github.com/yaad-index/personal-agent-orchestrator/commit/9137ab73541f7b7da381e996422e513e46f7c27c))
* **access:** an agent reaches a tool by the tags it carries ([#280](https://github.com/yaad-index/personal-agent-orchestrator/issues/280)) ([924c11a](https://github.com/yaad-index/personal-agent-orchestrator/commit/924c11af956b2374d481983a37b1ab8f172957cb))
* **action:** command grants and the allowlist matcher ([#260](https://github.com/yaad-index/personal-agent-orchestrator/issues/260)) ([269ba20](https://github.com/yaad-index/personal-agent-orchestrator/commit/269ba20040af37473c86c969fac52fe2ef47ca19))
* **action:** one package parses an action into the form the gate matches ([#259](https://github.com/yaad-index/personal-agent-orchestrator/issues/259)) ([0302d1f](https://github.com/yaad-index/personal-agent-orchestrator/commit/0302d1fd0908a6019535cf7922df5c40bd5ce7fe))
* **channel:** a gateway adapter, a bot that receives over a websocket gateway ([#325](https://github.com/yaad-index/personal-agent-orchestrator/issues/325)) ([fa80603](https://github.com/yaad-index/personal-agent-orchestrator/commit/fa80603c5c302f239bed407fe268bd67fd9678cb))
* **channel:** a voice note reaches the agent transcribed (ADR-0066 S2) ([#292](https://github.com/yaad-index/personal-agent-orchestrator/issues/292)) ([eef59b3](https://github.com/yaad-index/personal-agent-orchestrator/commit/eef59b33ca83c1d9410b3fc652d163aa3897d358))
* **channel:** photos and files reach the agent as a path it can open ([#287](https://github.com/yaad-index/personal-agent-orchestrator/issues/287)) ([ad5e6ac](https://github.com/yaad-index/personal-agent-orchestrator/commit/ad5e6accf7d41c44ec9c50d4c331de8539b297f4))
* **channel:** the gateway adapter shows actions as buttons and closes them when settled ([#327](https://github.com/yaad-index/personal-agent-orchestrator/issues/327)) ([f9d5085](https://github.com/yaad-index/personal-agent-orchestrator/commit/f9d5085d921a0c22d4e89522d45822441989a646))
* **channel:** the gateway adapter takes attachments and sends files ([#328](https://github.com/yaad-index/personal-agent-orchestrator/issues/328)) ([764b8c9](https://github.com/yaad-index/personal-agent-orchestrator/commit/764b8c96aac9008cfb3a05c0b272c437056ea962))
* **cli:** pao attach puts the operator on an agent's terminal ([#290](https://github.com/yaad-index/personal-agent-orchestrator/issues/290)) ([026b104](https://github.com/yaad-index/personal-agent-orchestrator/commit/026b1041accebe8d97fc6fdbfc921704f539e9af))
* **cmd:** stamp the version, commit and build time into pao ([#274](https://github.com/yaad-index/personal-agent-orchestrator/issues/274)) ([14ba97c](https://github.com/yaad-index/personal-agent-orchestrator/commit/14ba97c541b28d3030d834842c0c8a7234cdebc4))
* **compact:** a compactor starts a compaction at its moment and runs its fixed sequence (ADR-0069 C3) ([#306](https://github.com/yaad-index/personal-agent-orchestrator/issues/306)) ([c20aa13](https://github.com/yaad-index/personal-agent-orchestrator/commit/c20aa1311069c9b846dadf771afd5b4b9d84f513))
* **compact:** read each agent's context usage as its transcript is followed (ADR-0069 C2) ([#305](https://github.com/yaad-index/personal-agent-orchestrator/issues/305)) ([50a6c5c](https://github.com/yaad-index/personal-agent-orchestrator/commit/50a6c5cc052bc3e17b7104df3c9170b9d46742b7))
* **config:** a template or recipe its backend cannot run is refused when accepted (ADR-0068 S1) ([#297](https://github.com/yaad-index/personal-agent-orchestrator/issues/297)) ([a999a7c](https://github.com/yaad-index/personal-agent-orchestrator/commit/a999a7c9994c8ac9ae3e7e05d3487a161be41d8e)), closes [#194](https://github.com/yaad-index/personal-agent-orchestrator/issues/194)
* **config:** a template says how its backend gets past a start-up question (ADR-0067 P1) ([#289](https://github.com/yaad-index/personal-agent-orchestrator/issues/289)) ([380e9a6](https://github.com/yaad-index/personal-agent-orchestrator/commit/380e9a6de746c0923032f67faec7c629d1c30ca7))
* **config:** a template says how its backend is compacted, an agent carries its compact policy (ADR-0069 C1) ([#304](https://github.com/yaad-index/personal-agent-orchestrator/issues/304)) ([bd269b6](https://github.com/yaad-index/personal-agent-orchestrator/commit/bd269b6090f709f6781b3a519a133793bbd836ef))
* **config:** profiles are templates, agents are instances (ADR-0065 PR1a) ([#273](https://github.com/yaad-index/personal-agent-orchestrator/issues/273)) ([fb739b6](https://github.com/yaad-index/personal-agent-orchestrator/commit/fb739b6e1def5882a5962afed27a14cb610dc93f))
* **config:** skills sources, a tag's skills and a template's instructions file are configured and checked (ADR-0070 S1) ([#310](https://github.com/yaad-index/personal-agent-orchestrator/issues/310)) ([a1ce009](https://github.com/yaad-index/personal-agent-orchestrator/commit/a1ce0096d7d3aae0d7a0433c3141d09510e42b45))
* **config:** the tag registry: a tag is a bundle of tools and their deny/ask rules ([#279](https://github.com/yaad-index/personal-agent-orchestrator/issues/279)) ([f798296](https://github.com/yaad-index/personal-agent-orchestrator/commit/f79829661193973193f31c18947916093efea1d3))
* **control:** a menu no prompt answers is put to the operator ([#293](https://github.com/yaad-index/personal-agent-orchestrator/issues/293)) ([1a7fd5c](https://github.com/yaad-index/personal-agent-orchestrator/commit/1a7fd5c229228ddab038a1c01962bbd254419030))
* **control:** a running agent stopped at a menu is asked about ([#295](https://github.com/yaad-index/personal-agent-orchestrator/issues/295)) ([1097434](https://github.com/yaad-index/personal-agent-orchestrator/commit/1097434fa0f795c738cc68ae81aa9a412dbd46a5))
* **daemon:** a running agent's skills are kept current and it is told what changed (ADR-0070 S3) ([#312](https://github.com/yaad-index/personal-agent-orchestrator/issues/312)) ([f887f57](https://github.com/yaad-index/personal-agent-orchestrator/commit/f887f579e35eb969fb5362dda3aabb7e8b8bf716))
* **daemon:** an agent with a compact policy is prepared and compacted while it runs (ADR-0069 C4) ([#307](https://github.com/yaad-index/personal-agent-orchestrator/issues/307)) ([91e00a7](https://github.com/yaad-index/personal-agent-orchestrator/commit/91e00a7b4a1f1c91537393e91ce9b0aba328c94f))
* **daemon:** an agent's or a person's tags change while running, from the operator's surface (ADR-0068 S4) ([#301](https://github.com/yaad-index/personal-agent-orchestrator/issues/301)) ([8bd2989](https://github.com/yaad-index/personal-agent-orchestrator/commit/8bd2989c1abdd488c1e0e10e4f3110b160f0788b))
* **daemon:** an agent's skills are copied into its workdir and listed in its instructions file before it starts (ADR-0070 S2) ([#311](https://github.com/yaad-index/personal-agent-orchestrator/issues/311)) ([ac8c2da](https://github.com/yaad-index/personal-agent-orchestrator/commit/ac8c2da0834ce15333065a2e3697d5a88ee744aa))
* **daemon:** kept media is swept after its days (ADR-0066 S3) ([#294](https://github.com/yaad-index/personal-agent-orchestrator/issues/294)) ([e950e75](https://github.com/yaad-index/personal-agent-orchestrator/commit/e950e7551f56e7b7a48deabee06292cc34c1da33))
* **daemon:** run an opted-in operator task's in-scope calls under its standing authorization ([#249](https://github.com/yaad-index/personal-agent-orchestrator/issues/249)) ([896ad56](https://github.com/yaad-index/personal-agent-orchestrator/commit/896ad562383444d6c5c76f31d6e92c5e929f736e))
* **exec:** a one-off's exec runs end before its harvest, which takes what they made ([#266](https://github.com/yaad-index/personal-agent-orchestrator/issues/266)) ([68a6ebd](https://github.com/yaad-index/personal-agent-orchestrator/commit/68a6ebdef7cef1f66f60905e241f37c966133a84))
* **exec:** an exec call runs a script's exact bytes, and "always" binds to their hash ([#265](https://github.com/yaad-index/personal-agent-orchestrator/issues/265)) ([da5b3a4](https://github.com/yaad-index/personal-agent-orchestrator/commit/da5b3a422fde9b5c80853d0131b0bebad523362b))
* **exec:** pao offers each command grant as an exec tool and runs it over ssh ([#264](https://github.com/yaad-index/personal-agent-orchestrator/issues/264)) ([dc30ff4](https://github.com/yaad-index/personal-agent-orchestrator/commit/dc30ff4757c978b13efda3f233f66cb18cf0caaa))
* **gate:** a deny rule binds the operator and overrides any allow ([#246](https://github.com/yaad-index/personal-agent-orchestrator/issues/246)) ([f7b748b](https://github.com/yaad-index/personal-agent-orchestrator/commit/f7b748b69d5f8d124569d3e61c3b648ff7877a7c))
* **gate:** a shell command is admitted command by command, never by a pattern ([#261](https://github.com/yaad-index/personal-agent-orchestrator/issues/261)) ([a76b53d](https://github.com/yaad-index/personal-agent-orchestrator/commit/a76b53d5fddc8c9f5af4de5c59332f4a95b21986))
* **gate:** an ask rule puts an action to the operator even under standing authorization ([#255](https://github.com/yaad-index/personal-agent-orchestrator/issues/255)) ([80afb68](https://github.com/yaad-index/personal-agent-orchestrator/commit/80afb682d1e79d1137975cebd285cf9670fc0d6d))
* **gate:** an exec tool's commands are admitted by its grant, ahead of standing authorization ([#263](https://github.com/yaad-index/personal-agent-orchestrator/issues/263)) ([309ab4d](https://github.com/yaad-index/personal-agent-orchestrator/commit/309ab4dc2c38399de44ca2fe67fec48d72e9d038))
* **gate:** consult a task's standing authorization after the deny rules ([#247](https://github.com/yaad-index/personal-agent-orchestrator/issues/247)) ([9b5f4c5](https://github.com/yaad-index/personal-agent-orchestrator/commit/9b5f4c5e77c1c98763ccb45010fdb333fbdff1e5))
* **hostexec:** run one granted command over pao's own pinned ssh connection ([#262](https://github.com/yaad-index/personal-agent-orchestrator/issues/262)) ([fbf627c](https://github.com/yaad-index/personal-agent-orchestrator/commit/fbf627c8c23331af57888fe2e4914f3684e47f15))
* **identity:** refuse a subject named after a tag something carries (ADR-0065 pt6) ([#275](https://github.com/yaad-index/personal-agent-orchestrator/issues/275)) ([b96975c](https://github.com/yaad-index/personal-agent-orchestrator/commit/b96975c59b000aea4bc9718a28cd07509614c179))
* **recipe:** a recipe's profile is a template; the spawn's own settings sit on the recipe ([#277](https://github.com/yaad-index/personal-agent-orchestrator/issues/277)) ([cf9b430](https://github.com/yaad-index/personal-agent-orchestrator/commit/cf9b430eefa189dee311be4acd4f64f336aeafe2))
* **task:** a one-off starts from any recipe, carrying its recipe's and its task's tags (ADR-0068 S3) ([#300](https://github.com/yaad-index/personal-agent-orchestrator/issues/300)) ([acb84db](https://github.com/yaad-index/personal-agent-orchestrator/commit/acb84db4ce09a62059c9eb8f3bb12da50456d66c))
* **task:** let the owner keep a task's calls going to the gate ([#251](https://github.com/yaad-index/personal-agent-orchestrator/issues/251)) ([3a9a16e](https://github.com/yaad-index/personal-agent-orchestrator/commit/3a9a16e8eb7f41d9b477d2ceceb9483d9615684c))
* **task:** pause a one-off's run and dispatch it afresh on resume ([#248](https://github.com/yaad-index/personal-agent-orchestrator/issues/248)) ([fc018f6](https://github.com/yaad-index/personal-agent-orchestrator/commit/fc018f644a2b30a9945bd9c6dc9acfb09d7ed8d9))
* **tasks:** a task-admin agent may ask to make the operator's tasks and triggers, each act approved at the gate (ADR-0073) ([#331](https://github.com/yaad-index/personal-agent-orchestrator/issues/331)) ([29519ed](https://github.com/yaad-index/personal-agent-orchestrator/commit/29519eda94c34cc25bfc25838bd50346cc5e4446))
* **tasks:** a task-admin tag gives an agent the operator's view of tasks and the right to cancel them (ADR-0071) ([#322](https://github.com/yaad-index/personal-agent-orchestrator/issues/322)) ([6ad9984](https://github.com/yaad-index/personal-agent-orchestrator/commit/6ad99842ff04f3eb59b7fcf6cfbcfab2dc7757ff))
* **tasks:** those who may cancel a task may comment on, edit or release it, and someone else's text needs the operator's acceptance (ADR-0072) ([#324](https://github.com/yaad-index/personal-agent-orchestrator/issues/324)) ([355fc7c](https://github.com/yaad-index/personal-agent-orchestrator/commit/355fc7c219dd2726550da0f0518b33d653f3c6f1))
* **task:** tell a task's owner of its changes (ADR-0061) ([#238](https://github.com/yaad-index/personal-agent-orchestrator/issues/238)) ([3d531df](https://github.com/yaad-index/personal-agent-orchestrator/commit/3d531dfb67f0c5ef4d49a7875f9eceaa1321fa9d))
* **trigger:** a call trigger is fired by its own key over HTTP ([#233](https://github.com/yaad-index/personal-agent-orchestrator/issues/233)) ([8192d60](https://github.com/yaad-index/personal-agent-orchestrator/commit/8192d60ae0028fa793686cce47296c784ddc4b77))
* **trigger:** a trigger fires a task on a schedule or by hand ([#231](https://github.com/yaad-index/personal-agent-orchestrator/issues/231)) ([7ed8199](https://github.com/yaad-index/personal-agent-orchestrator/commit/7ed81996c5767c119232aeb4cda0b6101f57b4f8))
* **trigger:** a trigger may remind its owner instead of firing a task ([#234](https://github.com/yaad-index/personal-agent-orchestrator/issues/234)) ([b532b34](https://github.com/yaad-index/personal-agent-orchestrator/commit/b532b34bb0d49d92e7d6993b7a4ba7e507452ea3))
* **triggers:** a time trigger can fire weekly, on a day at a time ([#329](https://github.com/yaad-index/personal-agent-orchestrator/issues/329)) ([9d0fdb7](https://github.com/yaad-index/personal-agent-orchestrator/commit/9d0fdb77dd91481e4c897817dd6791ff74118caa))
* **ui:** a Nodes page shows the mesh: each node's role, address, key, heartbeat and directory count ([#313](https://github.com/yaad-index/personal-agent-orchestrator/issues/313) S5) ([#318](https://github.com/yaad-index/personal-agent-orchestrator/issues/318)) ([833e47b](https://github.com/yaad-index/personal-agent-orchestrator/commit/833e47bcb527515c036c2f7aa2996ec68fc16e4e))
* **ui:** a Recipes page lists each recipe and shows what a spawn from it runs on, carries and starts in ([#313](https://github.com/yaad-index/personal-agent-orchestrator/issues/313) S4) ([#317](https://github.com/yaad-index/personal-agent-orchestrator/issues/317)) ([b381725](https://github.com/yaad-index/personal-agent-orchestrator/commit/b381725d663fdc3738a4883862cbaf445c761097))
* **ui:** a Skills page shows each agent's resolved skills, their source, last delivery and problems, and every skills source ([#313](https://github.com/yaad-index/personal-agent-orchestrator/issues/313) S2) ([#315](https://github.com/yaad-index/personal-agent-orchestrator/issues/315)) ([7b8a76f](https://github.com/yaad-index/personal-agent-orchestrator/commit/7b8a76f1f50c9917ae4e0e3eb2d6f9b5919577f7))
* **ui:** a Tags page: each bundle, its tools and rules, and what carries it ([#283](https://github.com/yaad-index/personal-agent-orchestrator/issues/283)) ([580b82e](https://github.com/yaad-index/personal-agent-orchestrator/commit/580b82ea90fd75b6cf674ad4ab8114f6c07a79ef))
* **ui:** pick tags from those known and held, not free text ([#240](https://github.com/yaad-index/personal-agent-orchestrator/issues/240)) ([dbc596a](https://github.com/yaad-index/personal-agent-orchestrator/commit/dbc596a8d6c97b46c45a01938745ae385bfed956))
* **ui:** the Node page lists each backend in use with its templates, agents, accounts and recipes ([#313](https://github.com/yaad-index/personal-agent-orchestrator/issues/313) S3) ([#316](https://github.com/yaad-index/personal-agent-orchestrator/issues/316)) ([6f3551a](https://github.com/yaad-index/personal-agent-orchestrator/commit/6f3551ad7ffa666bfc3b76adabeba9d867a25d64))
* **ui:** the Profiles page edits agents and shows templates read-only (ADR-0065 PR1b) ([#276](https://github.com/yaad-index/personal-agent-orchestrator/issues/276)) ([2b4e7c0](https://github.com/yaad-index/personal-agent-orchestrator/commit/2b4e7c0474e1b92a309ddafc31835eb0924b5852))
* **ui:** the Tags page shows each tool's source and risk, a tag's skills, who carries it and whether it runs unattended ([#313](https://github.com/yaad-index/personal-agent-orchestrator/issues/313) S1) ([#314](https://github.com/yaad-index/personal-agent-orchestrator/issues/314)) ([766725c](https://github.com/yaad-index/personal-agent-orchestrator/commit/766725caa56c17d55f6fa44493c34f3923a476c8))
* **ui:** the triggers page ([#235](https://github.com/yaad-index/personal-agent-orchestrator/issues/235)) ([7649fbe](https://github.com/yaad-index/personal-agent-orchestrator/commit/7649fbe2d26b10db132aee395d07bff3e3d5fb11))


### Bug Fixes

* **backend:** the gate hook fails closed when it cannot run or runs too long ([#267](https://github.com/yaad-index/personal-agent-orchestrator/issues/267)) ([412fde9](https://github.com/yaad-index/personal-agent-orchestrator/commit/412fde97151302b887a5f69cff62327634bbbcc6))
* **channel:** a voice note, photo or file is refused with a reason, never dropped unseen ([#271](https://github.com/yaad-index/personal-agent-orchestrator/issues/271)) ([26140f1](https://github.com/yaad-index/personal-agent-orchestrator/commit/26140f1f849f6382f03b28e212a7a63a37054b58))
* **daemon:** log a failed agent action and say which restart step failed ([#291](https://github.com/yaad-index/personal-agent-orchestrator/issues/291)) ([38c1d01](https://github.com/yaad-index/personal-agent-orchestrator/commit/38c1d012c7bc79383b377469a8585eba113080a0))
* **task:** a task whose owner lost one of its tags is paused and shown, not run ([#230](https://github.com/yaad-index/personal-agent-orchestrator/issues/230)) ([c3e34ca](https://github.com/yaad-index/personal-agent-orchestrator/commit/c3e34cab4e826efc3069282d4e1657a597edea04))
* **tasks:** an agent lists and reads the task assigned to it ([#319](https://github.com/yaad-index/personal-agent-orchestrator/issues/319)) ([587f81b](https://github.com/yaad-index/personal-agent-orchestrator/commit/587f81b4a31c499f70aa18c92fe877c0b4e773a8))

## 0.1.0 (2026-11-28)


### Features

* **channels:** a channel is saved only once pao's code sent to its conversation is entered ([#223](https://github.com/yaad-index/personal-agent-orchestrator/issues/223)) ([797f3ba](https://github.com/yaad-index/personal-agent-orchestrator/commit/797f3ba17335fba8ae284945193bb7f93dc53751))
* **comm:** a message carries its sender to the agent only as the node or its profile says ([#227](https://github.com/yaad-index/personal-agent-orchestrator/issues/227)) ([c84f1e2](https://github.com/yaad-index/personal-agent-orchestrator/commit/c84f1e2fd8480cecbf0ff6abe40aa3af5a5abacc))
* **comm:** an agent may have a log channel, shown all it says and taking no input ([#226](https://github.com/yaad-index/personal-agent-orchestrator/issues/226)) ([c87e997](https://github.com/yaad-index/personal-agent-orchestrator/commit/c87e997cd363d609054de5623fca9f53d57a0f4e))
* **comm:** one provider carries many channels, and a sender is bound on the provider ([#221](https://github.com/yaad-index/personal-agent-orchestrator/issues/221)) ([6acf025](https://github.com/yaad-index/personal-agent-orchestrator/commit/6acf025dca2522e1cf9df1d2583e6c7c976056fa))
* **comm:** pao asks about an agent in its user's permission channel ([#225](https://github.com/yaad-index/personal-agent-orchestrator/issues/225)) ([5e7cd0f](https://github.com/yaad-index/personal-agent-orchestrator/commit/5e7cd0f863bfa541765409e898521f418b42e275))
