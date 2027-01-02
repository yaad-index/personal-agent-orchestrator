# Accounts and credentials

Every credential a node holds, where it is set, and who ends up holding it. None of them is ever written in `pao.yaml` itself, and none travels over a chat channel. A credential is named in the configuration, either as an environment variable of pao's or as one of the node's secrets.

## The node's secrets

`secrets:` names each credential the node holds, read from pao's environment or from a file:

```yaml
secrets:
  - name: review-token
    env: PAO_SECRET_REVIEW       # read from pao's environment
  - name: events-refresh
    file: secrets/events-refresh # read from a file; relative to pao.yaml
```

A secret an MCP server or an account names as its credential is that one's alone: no task can name it. Any other secret is given only to the agents that carry one of its `tags`, and a secret that lists none is given to no agent: put into their calls to the hosts it names, or else given as a file. That is in [tasks.md](tasks.md#secrets).

A node-root agent can manage these entries, but never a value: it names the file under `secrets/` or the variable, you set the value, and `check_secret` tells you whether it is readable, clean and accepted by the hosts it goes to, without showing it ([tags.md](tags.md#managing-secret-entries-from-an-agent)).

## Who holds what

| Credential | Set by | Who holds it |
|---|---|---|
| The operator's token | `token_env` in `pao.yaml` | Whoever calls the API, the command line and the UI as the operator. The UI's sign-in lasts 12 hours by default. Set `ui.operator_session_ttl` to change it. |
| The metrics token | a file `metrics.token_file` in `pao.yaml` names ([metrics.md](metrics.md#reaching-it)) | A scraper, to read `GET /metrics` and nothing else. Optional. |
| An agent's own token | pao, when the agent's session starts | The agent, to call pao's tools as itself. Kept in the state directory, readable by pao's user alone, so a restart keeps it. |
| A chat provider's bot token | `credential_env` or `credential_secret` on the provider ([channels.md](channels.md)) | pao alone. The Conversations page says whether it can be read, never what it is. |
| An MCP server's credential | `credential_env`, `secret` (with `header` or `secret_env`) or `oauth` on the server ([tags.md](tags.md)) | pao alone, which presents it to the server. No agent is given it. |
| An OAuth refresh token | `pao upstream authorize <config> <server>`, once ([tags.md](tags.md#a-server-whose-credential-is-an-oauth-refresh-token)) | pao, which writes it to its secret's file and renews access tokens with it. |
| The backend's login | the backend's own sign-in, or an account's `login` token ([budget.md](budget.md#a-subscriptions-login-token)) | The agents on that account. With `deliver: proxy`, an agent holds only a placeholder and pao's proxy fills in the token. |
| A task's secret | `secrets:` with `tags` ([tasks.md](tasks.md#secrets)) | The agents carrying one of its tags: as a placeholder pao's proxy fills in for the hosts it names, or as a file. |
| An exec host's key | a secret named by `key` on a host under `hosts:` ([commands.md](commands.md)) | pao alone, which runs the command on the host. |
| The agents' ssh keys | `ssh.keys` ([permissions.md](permissions.md#an-agents-own-ssh)) | pao, which signs for a sandboxed agent through an agent socket, with the key the agent's tag names for the host. The agent never sees a key. |
| A transcription endpoint's token | `speech.secret` ([channels.md](channels.md#photos-files-and-voice)) | pao alone. |

## Accounts

An *account* is what an agent's backend draws on, such as a subscription. It is named under `accounts:`, a profile names the one its agents draw on, and a profile that names none never starts a one-off. pao knows how much of each account is left and holds work back from one at its floor. [budget.md](budget.md) covers accounts, what is read and how a fault is overridden.

## What the sandbox keeps out

Every agent runs sandboxed, so a file a secret is read from and pao's state directory are hidden from it, though pao's user can read them ([permissions.md](permissions.md#a-node-that-cannot-sandbox)). A node that cannot sandbox starts no agent. Anything else running as pao's user reaches what that user reaches, so keep credentials an agent must never read out of that user's reach elsewhere on the node.
