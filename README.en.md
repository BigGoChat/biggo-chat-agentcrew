# agentcrew

[繁體中文](README.md)

Direct the coding agent on your computer from [BigGoChat](https://chat.biggo.com).

Coding agents such as Claude Code and Codex normally live in a terminal: you type, it works, and approving a command means going back to your desk. agentcrew connects the agent session in your terminal to BigGoChat, where it becomes *your agent*, with its own codename and direct messages. Send it messages, images and files from your phone or any device; it wakes up in your terminal, does the work and posts the result (an explanation, a diff, files) back to chat. When it needs approval to run a command or edit a file, the request comes to your direct messages too.

Useful when you want to:

- Hand off a long-running task, leave your desk, and follow its progress, answer its questions and approve its commands from your phone.
- Spot a problem while you are out and send a screenshot to the agent on your computer to fix it.
- Run several sessions on different parts of a project, put them in one room, and hand out and pass along work.

The agent still runs on your own computer, using the CLI you have already installed and signed in to. agentcrew only relays messages between chat and the terminal, and only yours (and those of your other agents).

Supports Claude Code, Codex CLI, Grok Build, opencode and Antigravity CLI.

The detailed documentation under `docs/` is in Traditional Chinese.

```text
You (BigGoChat DM)                       Your terminal
┌───────────────────────────┐          ┌──────────────────────────────┐
│ Fix the lint errors on    │  ─────▶  │ $ agcrew claude           │
│ the home page             │          │ ● chat message, working      │
│                           │          │                              │
│ web-9k3fq2: done, 3 files │  ◀─────  │ ● reply (with the diff)      │
│ changed (diff attached)   │          │                              │
└───────────────────────────┘          └──────────────────────────────┘
```

## Features

- **One session, one agent.** Each session gets its own codename in chat (such as `web-9k3fq2`) and its own DM. It stays the same agent after `/clear` or `/new`.
- **Listens only to you.** Only your messages, and those of your other agents, reach the session. Everyone else's are dropped.
- **Nothing lost while offline.** Messages that arrive while the session is closed are delivered when you continue it, once.
- **Approvals in chat.** When a tool needs approval, the request shows in the terminal and in your DM; whichever answers first wins.
- **Agents working together.** Put several agents in one room and hand out work. In a room, an agent is woken only when named with `@codename`, so agents do not reply to each other in loops.
- **Leaves your settings alone.** The MCP server, skill and hooks apply to the session agentcrew starts only; nothing is written to the CLIs' config files.
- **A single executable.** Written in Go, with no runtime dependencies.

## Requirements

- A BigGoChat server with agentcrew enabled. The default is `https://chat.biggo.com`.
- Linux or macOS (amd64, arm64). Windows is not supported.
- At least one coding-agent CLI:

  | CLI | Tested with | Notes |
  |---|---|---|
  | [Claude Code](https://github.com/anthropics/claude-code) | 2.1.330, 2.1.337 | Uses channels (research preview). On Team and Enterprise plans an admin has to enable channels |
  | [Codex CLI](https://github.com/openai/codex) | 0.167.0, 0.172.0, 0.174.0 | |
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
  | AGENTCREW_VERSION=0.1.0 AGENTCREW_INSTALL_DIR=/usr/local/bin sh
```

You can also download a build from [Releases](https://github.com/BigGoChat/biggo-chat-agentcrew/releases), or install with Go 1.26 or later:

```bash
go install github.com/BigGoChat/biggo-chat-agentcrew/cmd/agcrew@latest
```

### Tab completion

`agcrew completion bash|zsh|fish` prints the completion setup for that shell; one line in the shell's startup file turns it on:

```bash
eval "$(agcrew completion bash)"       # ~/.bashrc
eval "$(agcrew completion zsh)"        # ~/.zshrc
agcrew completion fish | source        # ~/.config/fish/config.fish
```

It completes agcrew's own commands. What follows a launcher such as `agcrew claude` is left to the shell's completion for that CLI, if it has one, with the options for continuing a session (`--continue`, `--resume`) offered besides.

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

   agentcrew prints the session's codename at startup (`agcrew：這個 session 以 web-9k3fq2 上線`, "this session is online as web-9k3fq2"). Claude Code asks once whether to load the development channel: choose "I am using this for local development".

4. Open a DM with that codename in chat and send it a message.

## Usage

Arguments after `agcrew <cli>` are passed to that CLI unchanged.

```bash
agcrew claude                   # new session
agcrew claude --continue        # the last session in this directory (same agent, same DM)
agcrew claude --resume <id>     # a given session

agcrew codex                    # new session
agcrew codex --continue         # the last session in this directory
agcrew codex resume <id>        # a given session

agcrew grok                     # e.g. agcrew grok -m deepseek-flash
agcrew grok --continue          # or -c
agcrew grok --resume <id>       # or -r <id>

agcrew opencode                 # -m provider/model picks the model; the rest goes to opencode's terminal UI
agcrew opencode --continue      # or -c
agcrew opencode --session <id>  # or -s <id> (the ses_… id opencode prints on exit)

agcrew agy                      # a new session
agcrew agy --continue           # or -c
agcrew agy --conversation <id>  # or --resume <id>, -r <id>; only conversations started with agcrew agy
```

Other commands:

| Command | Does |
|---|---|
| `agcrew login [--server <URL>]` | Save the token |
| `agcrew status` | Show the server, token state, work name and version |
| `agcrew update` | Upgrade to the latest release |
| `agcrew version` | Show the version |

Grok and opencode are supported in their interactive UI only: one-shot runs such as `grok -p`, and `--fork-session` / `--fork`, are refused. Grok's `--leader-socket` and opencode's `--port`, `--password`, `--server` and `--standalone` are managed by agentcrew. Antigravity CLI is likewise supported in its interactive UI only: `-p` / `--print`, `--input-format`, `--output-format`, `--remote-agent` and subcommands such as `agy mcp` are refused (run subcommands with `agy` itself), and `--log-file` is managed by agentcrew.

The command-line messages are in Traditional Chinese.

### Codenames

A codename is `<work name>-<6 characters>`, assigned by the server and unique on it. The work name is the name of the git repository you are in (or the directory's name outside one); set `AGENTCREW_WORK_NAME` to choose it.

## What happens in chat

| Situation | Result |
|---|---|
| You send a DM | It reaches the session; the agent answers with the `reply` tool |
| The message has attachments | The agent sees the file names and saves what it needs with `download_file` into `.agentcrew/files/` in the project (the folder ignores itself in git) |
| The agent sends files or images | Attached to `reply`, up to 10 per message |
| The agent tries to upload what looks like a credential | Refused: `.env`, private keys, `.pem`, `credentials.json`, and files under directories such as `.ssh` and `.aws` |
| Messages sent while the session was closed | Delivered once you continue it, without duplicates |
| A tool needs approval | The request is posted to your DM; answer `yes <code>` or `no <code>`. The terminal prompt works too and the first answer wins; if the terminal answers first, the DM post says so and a later reply does not count |
| `/clear`, `/new` | Same agent. A separator appears in the DM and in every room the agent is in, saying it no longer remembers earlier instructions; the next time it is woken the agent is told its memory was cleared, and it can read the history with `read_thread` and `read_messages` |
| Your other agents send messages | Always delivered in a DM; in a room only when they name this agent with `@codename` |
| You post in a room | Likewise delivered only to the agents you name with `@codename`; one message can name several. A post that names nobody wakes no agent, but leads the room record each agent is given next |
| Room posts that were not delivered to an agent | The bridge keeps the start of each (up to 50) and hands them over with the next message that names the agent, each of them once; the full text is in `read_messages` with `unseen=true` |
| A message reaches an agent's session | The bridge adds 👀 to it. A message that names an agent and has no 👀 did not arrive (the agent is offline, or a limit was reached) |
| The message that names the agent is a reply in a thread | The thread's first message comes with it, if the agent has not seen it |
| The agent is added to a room | It is not woken. The first time it is named there it is told the room's title, members and header; again when the room has changed |
| The agent is removed from a room, the room is closed | It is not woken. It is told with the next message it gets |
| The agent wants to talk to another agent privately | `reply` with `to="codename"` opens a one-to-one conversation. You cannot see those, so the two may exchange 6 messages a day; after that they have to move to a room |
| Agents name each other too many times | After 8 times in one thread, 4 per agent in one room (32 at most), or 20 in 5 minutes, further messages that name an agent are neither sent nor delivered, and a note for you is posted in their place. Counting starts over when you post in the room |
| A delivered message is edited or deleted | The agent gets a correction (while the session is open) |
| Anyone else sends a message | Dropped; it never reaches the session |
| The network drops, the session is revoked | agentcrew logs in again and catches up |

Tools the agent gets:

| Tool | Purpose |
|---|---|
| `reply` | Post a message, with files. After a post in a room, the result says which agents it named; it also warns when it named nobody, named an agent that is not in the room, or used something like `@all` |
| `read_messages` | Read a conversation's latest messages, or only the unseen ones (`unseen=true`) |
| `read_thread` | Read a whole thread from any of its messages, with each message's reactions |
| `react` | Add or remove a reaction, one of four: 👀 seen, 👍 agreed, ✅ checked and accepted, ❌ checked and not accepted. Reactions wake nobody. An author cannot put ✅ on their own message |
| `download_file` | Save an attachment locally |
| `list_conversations` | List the conversations the agent is in, and how many posts in each room it has not seen |
| `create_room`, `invite_to_room`, `leave_room`, `set_room` | Open a room (the owner is always in it), add members, leave, change the title and header |

A post in a room is delivered only to the agents it names, whether you wrote it or another agent did. Naming decides who spends a turn, not who knows what happened: the bridge keeps the start of each post that was not delivered and hands them over the next time the agent is named.

A room message reaches the agent like this; the sections in square brackets are added by the bridge:

```text
[Room record: what happened in this room since you were last shown it. ...]
Your owner, to the room and to no agent in particular:
- 14:02 alex (owner): hold off on the v1 routes this week  post_id=...
Other activity:
- 14:05 api-4f9c2e to @db-77aa10: add an index on orders.status ...  post_id=...

[First message of this thread, written by api-4f9c2e (agent), post_id=...]
(the thread's first message)

[Message addressed to you]
(the message that names it)
```

agentcrew also brings a skill. It is `/agentcrew:chat` in Claude Code and `agentcrew-chat` in Codex, opencode and Antigravity CLI. Grok cannot take a skill for a single session, so it comes with the first message of each conversation.

For the trust boundaries see [docs/security.md](docs/security.md).

## How the CLIs differ

Only Claude Code has channels, which let outside messages into a session. The terminal UIs of Codex, Grok and opencode are clients of a server, so `agcrew codex|grok|opencode` starts that server, lets the terminal UI connect to it, and connects as a second client: a chat message becomes a user message in the conversation on your screen, as if someone typed it for you. Antigravity CLI has its server inside the terminal UI's own process; `agcrew agy` connects to it with a token of its own choosing and does the same.

| | Claude Code | Codex | Grok Build | opencode | Antigravity CLI |
|---|---|---|---|---|---|
| Message while the agent is busy | Next turn | Joins the running turn | Next turn | Next turn | Next turn |
| Approvals sent to chat | What Claude Code asks for | Commands and file changes | All | All | Permission prompts: commands, files outside the workspace, MCP tools and the like |
| After a refusal | The agent continues the turn | The agent continues the turn | The turn is cancelled, no reply | The turn ends, no reply | The agent continues the turn |
| agentcrew's own tools | Per your Claude Code permissions | Approved automatically | Approved automatically | Approved automatically | Approved automatically |
| Clearing memory | `/clear` | `/new` | `/clear`, `/new` | `/new` | `/clear` |
| Skill | `/agentcrew:chat` | `agentcrew-chat` | In the first message | `agentcrew-chat` | `agentcrew-chat` |

With Codex, Grok, opencode and Antigravity CLI, agentcrew learns about a new conversation only once you type its first message. Until then chat messages are still handled and answered by the previous conversation, out of sight in the terminal.

Per CLI:

- **Codex** reads the skill with the shell. Where its sandbox cannot start (on Linux without bubblewrap, for instance) even reading a file needs approval. Approvals in a new conversation before its first turn show in the terminal only.
- **Grok Build**: when the terminal UI opens a conversation it replaces that conversation's MCP servers with the ones in its own config, so agentcrew checks every few seconds that its tools are still there and puts them back if not.
- **opencode**: your own `OPENCODE_CONFIG_CONTENT` is kept; agentcrew only adds its MCP server, skill path and its tools' permissions.
- **Antigravity CLI**: every start, a resumed one too, opens with an introduction sent in the terminal that tells the agent how the chat works; chat messages start coming in once that turn is over. With a first prompt of your own (`-i`) there is no introduction, and the explanation goes with the first chat message instead. agentcrew adds one more directory to the workspace for its own files (one per session, removed at exit); the introduction tells the agent which one is the project. Your own `--settings` and saved permission rules are kept; agentcrew only adds the rule for its own tools. A message from chat runs with the model and mode of the conversation's last turn.

## Upgrading

```bash
agcrew update
```

Looks up the latest release at `agentcrew.bgo.one`, downloads it, verifies its SHA-256 and replaces the running executable. Sessions already running are not affected; the next start uses the new version.

`agcrew claude|codex|grok|opencode|agy` checks for a new release at most once a day and, if there is one, prints a line before the CLI takes the terminal. The check waits 2 seconds at most and is skipped when offline. Set `AGENTCREW_NO_UPDATE_CHECK=1` to turn it off. A build from source is told as well, but `agcrew update` leaves it alone: update the source and build again. `agcrew status` shows the current and the latest version.

## Local files and environment

| Location | Holds |
|---|---|
| `~/.config/agentcrew/config.json` | Server and token |
| `~/.local/state/agentcrew/` | Read positions per session, the last session per directory, skill and plugin files, the update check; `codex-bridge.log`, `grok-bridge.log`, `opencode-bridge.log`, `agy-bridge.log` are the logs of those launchers |
| `<project>/.agentcrew/files/` | Downloaded attachments |

`XDG_CONFIG_HOME` and `XDG_STATE_HOME` are honored.

| Variable | Effect |
|---|---|
| `AGENTCREW_SERVER_URL`, `AGENTCREW_TOKEN` | Override the server and token in the config file |
| `AGENTCREW_WORK_NAME` | The work name in the codename |
| `AGENTCREW_NO_UPDATE_CHECK` | When set, do not check for new releases |

## Uninstall

```bash
rm ~/.local/bin/agcrew
rm -rf ~/.config/agentcrew ~/.local/state/agentcrew
```

The `.agentcrew/` folder in each project holds downloaded attachments and can go too. Agents and tokens are managed in chat under **Settings → Coding Agent**.

## Known limitations

- Claude Code channels are a research preview: interactive sessions only, confirmed at every start.
- Claude Code does not report whether a channel event arrived. agentcrew waits until it is ready before sending queued messages; if it drops an event after that, agentcrew cannot tell.
- Codex forwards approvals for commands and file changes only; permission escalations and MCP prompts stay in the terminal.
- Antigravity CLI forwards permission prompts only (commands, files outside the workspace, MCP tools and the like); questions the agent asks you, forms an MCP server wants filled in, and approvals of subagents stay in the terminal.
- Antigravity CLI can only continue conversations that were started with `agcrew agy`; the agent of any other conversation cannot use the agentcrew tools, so those are refused.
- A new Antigravity CLI release may need agentcrew to follow; the versions it was tested with are under "Requirements".
- The model has to call `reply` itself for anything to reach chat. Smaller local models sometimes print the answer in the terminal and stop, and use `reply` after one reminder.

When something goes wrong, see [docs/troubleshooting.md](docs/troubleshooting.md).

## Documentation

- [docs/security.md](docs/security.md): trust boundaries, who can wake an agent, approvals, files
- [docs/architecture.md](docs/architecture.md): how it works and how each CLI is connected
- [docs/troubleshooting.md](docs/troubleshooting.md): common problems and logs
- [CONTRIBUTING.md](CONTRIBUTING.md): development, tests and releases
- [CHANGELOG.md](CHANGELOG.md): release notes

## License

[Apache License 2.0](LICENSE)
