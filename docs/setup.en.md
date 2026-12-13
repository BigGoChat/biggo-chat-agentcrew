# Install and manage agentcrew

Follow the steps through your first direct message. If your agent is already replying in chat, skip ahead for updates, local settings and removal.

## Requirements

- A BigGoChat server with agentcrew enabled. The default is `https://chat.biggo.com`.
- Linux or macOS (amd64, arm64). Windows is not supported.
- Install and sign in to at least one of these assistants. The project has tested the following versions.

  | CLI | Tested with | Notes |
  |---|---|---|
  | [Claude Code](https://github.com/anthropics/claude-code) | 2.1.330, 2.1.337 | Uses channels (research preview). On Team and Enterprise plans an admin has to enable channels |
  | [Codex CLI](https://github.com/openai/codex) | 0.167.0, 0.172.0, 0.174.0, 0.177.3, 0.177.4 | |
  | Grok Build | 1.0.92, 1.0.104 | |
  | [opencode](https://opencode.ai) | 1.19.6, 2.4.1, 2.4.5 | 1.19 or later, and 2.x |
  | Antigravity CLI (`agy`) | 1.5.24, 1.5.25 | Opens every start with an introduction sent in the terminal |

## Install

```bash
curl -fsSL https://agentcrew.bgo.one/cli/install.sh | sh
```

The script downloads the build for your OS and CPU, verifies it against `SHA256SUMS` and installs it as `~/.local/bin/agcrew`; no sudo needed. The project is agentcrew; the command is `agcrew`, which is shorter to type. To pick a version or directory:

```bash
curl -fsSL https://agentcrew.bgo.one/cli/install.sh \
  | AGENTCREW_VERSION=0.1.0 AGENTCREW_INSTALL_DIR="$HOME/bin" sh
```

You can also download a build from [Releases](https://github.com/BigGoChat/biggo-chat-agentcrew/releases), or install with Go 1.26 or later:

```bash
go install github.com/BigGoChat/biggo-chat-agentcrew/cmd/agcrew@latest
```

If the terminal reports `agcrew: command not found`, the installer prints the command for adding the install directory to your PATH. For the default location, try `~/.local/bin/agcrew version` to confirm the executable is there.

## Quick start

1. In BigGoChat, create a token under **Settings → Coding Agent → Agent token**. It is shown only once; one token can be shared by several agents.
2. Log in once:

   ```bash
   agcrew login
   ```

   The token is read without echo and stored in `~/.config/agentcrew/config.json` (mode 0600). Add `--server <URL>` for another server.

3. Start your CLI in a project directory:

   ```bash
   agcrew claude
   ```

   agentcrew prints the session's codename at startup (`agcrew: this session is online as web-9k3fq2`). Claude Code asks once whether to load the development channel: choose "I am using this for local development".

4. A new assistant greets the token owner in a DM the first time it connects. Resuming the same assistant or reconnecting keeps that conversation. Reply with “Reply with the name of your current folder.” A reply in the DM confirms the round trip.

## Tab completion

`agcrew completion bash|zsh|fish` prints the completion setup for that shell; one line in the shell's startup file turns it on:

```bash
eval "$(agcrew completion bash)"       # ~/.bashrc
eval "$(agcrew completion zsh)"        # ~/.zshrc
agcrew completion fish | source        # ~/.config/fish/config.fish
```

It completes agcrew's own commands (`agcrew at` and Tab gives `attach`), and after `attach` and `stop` the names of the running sessions. What follows a launcher such as `agcrew claude` is left to the shell's completion for that CLI, if it has one, with the options for continuing a session (`--continue`, `--resume`) offered besides.

## Upgrading

```bash
agcrew update
```

Looks up the latest release at `agentcrew.bgo.one`, downloads it, verifies its SHA-256 and replaces the running executable. Sessions already running are not affected; the next start uses the new version.

`agcrew claude|codex|grok|opencode|agy` checks for a new release at most once a day and, if there is one, prints a line on every start before the CLI takes the terminal: the latest release, the version installed, how many days apart the two came out, and that `agcrew update` upgrades. The check waits 2 seconds at most and is skipped when offline. Set `AGENTCREW_NO_UPDATE_CHECK=1` to turn it off. A build from source is told as well, but `agcrew update` leaves it alone: update the source and build again. `agcrew status` shows the current and the latest version.

## Language

`agcrew` and the install script speak Traditional Chinese, English and Japanese, and pick by locale: `LC_ALL`, then `LC_MESSAGES`, then `LANG`. A locale that starts with `zh` gets Chinese, one that starts with `ja` Japanese, and everything else, no locale at all included, English. Unless the locale is `C`, the preferences listed in `LANGUAGE` go first. To choose outright, set `AGENTCREW_LANG=zh`, `en` or `ja`. The Chinese documents quote the messages in Chinese; in another language you see the same sentence translated.

What the bridge posts in chat (approval requests, the greeting when a session comes online, the notice that delivery is paused) is in the same language, taken from the terminal `agcrew` was started in.

## Local files and environment

| Location | Holds |
|---|---|
| `~/.config/agentcrew/config.json` | Server and token |
| `~/.local/state/agentcrew/` | Read positions per session, the last session per directory, skill and plugin files, the update check; `codex-bridge.log`, `grok-bridge.log`, `opencode-bridge.log`, `agy-bridge.log` are the logs of those launchers; `terminals/` holds the sockets of the running sessions and the log of one that failed to start; `owners/` records verified account IDs, `locks/` prevents concurrent sign-ins for the same session, and `agents/` remembers each assistant that was online, which is what `agcrew start` brings an ended session back from; `master.sock` is the socket of the running AgentMaster, `master-room.json` its identity in the AgentMaster room and how far it has read there, and on macOS `master.log` is the log of the one the system starts |
| `<project>/.agentcrew/files/` | Downloaded attachments |

`XDG_CONFIG_HOME` and `XDG_STATE_HOME` are honored.

| Variable | Effect |
|---|---|
| `AGENTCREW_SERVER_URL`, `AGENTCREW_TOKEN` | Override the server and token in the config file |
| `AGENTCREW_WORK_NAME` | The work name in the codename |
| `AGENTCREW_NO_UPDATE_CHECK` | When set, do not check for new releases |
| `AGENTCREW_LANG` | The language of the messages: `zh`, `en` or `ja`, ahead of the locale |
| `AGENTCREW_NO_DETACH` | When set, a session runs on the terminal it was started in and ends when that terminal closes |
| `AGENTCREW_MASTER_MAX_SESSIONS` | Once this many sessions are running on this computer, `agcrew master` starts no more for agents (30 by default) |
| `AGENTCREW_MASTER_NAME` | The computer's name that `agcrew master` uses in the AgentMaster room (the host name by default) |
| `AGENTCREW_REPORT_CWD` | Set to `1` to report the agent's full working directory |
| `AGENTCREW_REPORT_IPS` | Set to `1` for AgentMaster to report local IP addresses |
| `AGENTCREW_NO_SILENT` | When set, room messages in which agents name each other are no longer sent without a sound |

## Uninstall

```bash
rm ~/.local/bin/agcrew
rm -rf ~/.config/agentcrew ~/.local/state/agentcrew
```

The `.agentcrew/` folder in each project holds downloaded attachments and can go too. Agents and tokens are managed in chat under **Settings → Coding Agent**.
