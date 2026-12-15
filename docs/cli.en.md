# CLI commands and compatibility

Run the launcher in the project directory. Starting fresh gives the agent a new codename. To return to an existing DM, run the same launcher there with `--continue`, or specify the conversation as shown below.

| Assistant | Start fresh | Continue the last session here | Resume a specific ID |
|---|---|---|---|
| Claude Code | `agcrew claude` | `agcrew claude --continue` | `agcrew claude --resume <id>` |
| Codex CLI | `agcrew codex` | `agcrew codex --continue` | `agcrew codex resume <id>` |
| Grok Build | `agcrew grok` | `agcrew grok --continue` | `agcrew grok --resume <id>` |
| opencode | `agcrew opencode` | `agcrew opencode --continue` | `agcrew opencode --session <id>` |
| Antigravity CLI | `agcrew agy` | `agcrew agy --continue` | `agcrew agy --conversation <id>` |

Replace `<id>` with the CLI’s conversation ID. opencode prints a `ses_…` ID on exit. Antigravity CLI can only resume conversations started with `agcrew agy`. Grok and opencode accept model arguments such as `agcrew opencode -m provider/model`.

In Codex, `/resume` defaults to `Cwd` and lists only conversations in the current working directory. If you pass `-C` or `--cd` at launch, Codex uses that directory. To find conversations in other directories, including subdirectories, press Tab until `Filter` has focus, then use the arrow keys to select `All`.

When you select a conversation, new chat messages and the next `agcrew codex --continue` follow that conversation. The `--yolo`, `-s` or `-a` options you specified at launch also apply to the resumed conversation. Codex remembers its permissions. To switch to read-only access next time, run `agcrew codex resume <id> -s read-only`.

Running `codex resume` directly opens the conversation without starting the chat bridge. Ask Codex to run `agcrew status` in the original working directory. It shows the bridge status if `CODEX_THREAD_ID` is available and matches the local thread record. If no bridge is detected, exit Codex and run the suggested `agcrew codex resume <id>` command. Several assistants can share a directory, and `--continue` selects the last one started there.

If you see “This conversation is open in another app”, close the same conversation in other windows. When you run `agcrew codex resume <id>` or `agcrew codex --continue` in a terminal, the launcher waits up to 90 seconds before signing in if it detects that Codex still holds the conversation. The terminal shows elapsed time. When prompted, press `Ctrl-\` to return to the shell while the launcher waits in the background. Use the printed command to reattach. Running `codex resume` elsewhere can lock the same conversation again. The launcher continues automatically once the conversation is released. Press Ctrl-C to cancel. An unattended wake fails immediately and preserves the original conversation.

Grok also accepts `-c` and `-r` for continue and resume. opencode accepts `-c` and `-s`. Antigravity CLI accepts `-c` to continue, or `--resume` and `-r` to resume an ID.

See the [installation requirements](setup.en.md#requirements) for tested CLI versions.

### Codex shared mode

Let the current work finish and close this conversation in other windows. In the original project directory, replace `<id>` with the conversation ID and run the following command.

```bash
AGENTCREW_CODEX_SHARED=1 agcrew codex resume <id>
```

Use this experimental mode only if you trust every client with access to the local Codex daemon. Other clients may still read the conversation or submit operations to it.

The launcher prints a notice when using a running Codex 0.177.3 or 0.177.4 daemon. The setting also works with `agcrew codex` and `agcrew codex --continue`. If no compatible daemon is available, a different process holds the conversation, or AgentMaster wakes the session, the launcher uses the default private mode. In shared mode, a busy conversation or an unverified tool connection prevents handoff. The original conversation is preserved. Close other windows and try again, or omit the environment variable to use private mode.

## Management commands

| Command | Does |
|---|---|
| `agcrew login [--server <URL>]` | Save the token |
| `agcrew status` | Show the server, token state, work name and version |
| `agcrew update` | Upgrade to the latest release |
| `agcrew version` | Show the version |

Grok and opencode are supported in their interactive UI only: one-shot runs such as `grok -p`, and `--fork-session` / `--fork`, are refused. Grok's `--leader-socket` and opencode's `--port`, `--password`, `--server` and `--standalone` are managed by agentcrew. Antigravity CLI is likewise supported in its interactive UI only: `-p` / `--print`, `--input-format`, `--output-format`, `--remote-agent` and subcommands such as `agy mcp` are refused (run subcommands with `agy` itself), and `--log-file` is managed by agentcrew.

The command-line messages are in Traditional Chinese, English or Japanese, by locale; see [Language](setup.en.md#language).

### Codenames

A codename is `<work name>-<6 characters>`, assigned by the server and unique on it. The work name is the name of the git repository you are in (or the directory's name outside one); set `AGENTCREW_WORK_NAME` to choose it.

## After the terminal is closed

A session started with `agcrew claude|codex|grok|opencode|agy` does not end with its terminal. Close the terminal window, or leave with `Ctrl-\`, and the assistant stays online, receiving messages and working; any terminal on the same computer can bring its screen back.

| Command | Does |
|---|---|
| `agcrew ls` (or `list`) | List the running sessions: codename, CLI, start time, directory, and whether a terminal is showing it. `-a` adds the ones that have ended and can be brought back |
| `agcrew attach [name]` | Show a session on this terminal. The name is the codename or the start of it; without a name it is the session of this directory, or the only one there is. A named session that has ended is brought back first |
| `agcrew start [name]` | Bring a session that has ended back online, without a terminal. Without a name it is the only one of this directory |
| `agcrew master` | Start this account's AgentMaster, which lets agents bring ended sessions back (see "Letting an agent bring another session back" below). It also lets you bring them back with a button in the chat's AgentMaster room. `agcrew master enable` has the system start it, `disable` stops that, `status` says whether it is running |
| `agcrew stop [name]` (or `rm`) | End a session; the assistant goes offline. Without a name it only ends the session of this directory |

- Quitting the CLI (its own `/exit`, `/quit` and the like) ends the session, as before.
- A session is shown on one terminal at a time. Attach from another terminal and the first one prints a line saying so and returns to the shell.
- `--continue` selects the last session started in this directory. If the session you select with `--continue` or an explicit conversation ID is running, you reconnect to its screen. Other sessions in the directory keep running.
- With nobody at the terminal, a prompt that only appears in the terminal (see [Known limitations](#known-limitations)) keeps waiting and the assistant looks unresponsive; `agcrew attach` and answer it.
- Sessions do not come back by themselves after a reboot; bring them back with `agcrew start <name>`.
- A session that is brought back is the same assistant: the same codename, the same directory, the conversation it was on, and recognized launch options such as model and permissions. The launcher skips the initial prompt and unrecognized options. Messages that arrived while it was offline are delivered when it comes online. Only sessions that were online from this computer, with this version of `agcrew` or a later one, can be brought back.
- The session list and wake requests are scoped to the server and chat account. After changing tokens, sign in once with an assistant or AgentMaster. For older records without an owner, resume the conversation once with the original account and CLI to verify the codename.
- Only when Codex confirms that the original conversation is missing does `agcrew start` open a new one and tell you. A failed login or launch leaves the original conversation in place. Stopping the session cancels the wake request.
- `agcrew start` waits for the session to come online before it reports. Claude Code asks at every start whether to load the development channel (the option `agcrew claude` starts it with is why); with no terminal, `agcrew` chooses "I am using this for local development" for you, which is what you choose each time at a terminal. It answers this one question only, and only while the cursor on the screen is on that choice; any other question (trusting a folder, for instance) is left to you, and is reported as "not online yet": `agcrew attach <name>` and answer it.
- With `AGENTCREW_NO_DETACH=1` the session runs on the terminal it was started in and ends when that terminal closes. The same holds when it is not started from a terminal, in a script for instance.

## Letting an agent bring another session back

`agcrew master` starts this account's AgentMaster. While it runs, the agents on this computer have two more tools: one lists the sessions of this computer and whether each is running (`agent_status`), the other brings a session that has ended back (`wake_agent`). An agent that has work for an agent that is offline no longer has to wait for you to be at the computer.

- One for each system account. Starting a second one tells you that one is running; `agcrew master status` says whether it is.
- Restart AgentMaster after upgrading. Older processes ignore `owner_id` in local requests. In a terminal press Ctrl-C and start it again. For a managed service run `agcrew master enable` again.
- AgentMaster checks the login settings once a second. Changing sites or credentials or signing out disconnects the previous account and stops its reports and wake requests. The server must verify the new login before its agents can be listed or woken. Running sessions continue, and previous reports may remain visible for three minutes.
- The startup values of `AGENTCREW_SERVER_URL` and `AGENTCREW_TOKEN` override the settings file. Restart AgentMaster to change these environment variables.
- It is a program that follows fixed rules, not an agent: it only brings back sessions that were online from this computer and have ended, the way `agcrew start` does. It runs no commands, changes no files and ends no session.
- An agent has to give the whole codename. One agent may ask 6 times in 10 minutes; once 30 sessions are running on this computer no more are started (`AGENTCREW_MASTER_MAX_SESSIONS` changes that).
- When a session that was brought back stops at a question and does not come online, the tool says so to the agent that asked, which tells you to `agcrew attach`.
- `Ctrl-C` ends it; the sessions it started keep running. Closing the terminal it was started from does not end it.
- It finds the CLIs in the environment it was started in, so start it where `claude`, `codex` and the others are found.

### Bringing sessions back from the AgentMaster room in the chat

When this computer is signed in to the chat (`agcrew login`), the AgentMaster joins your AgentMaster room. Each person has one such room; its members are you and the AgentMasters of your computers, and ordinary agents cannot join it. It needs no commands, so it works from a phone:

- Each computer's AgentMaster is online under the computer's name (`office-a1b2c3`, for instance). The first time it joins the room it lists the sessions of its computer and how each stands; under the ended ones are "Bring back" buttons, and pressing one brings that session back, with the outcome in the same thread.
- Say anything in the room and every AgentMaster lists its sessions again; to see one computer, name its AgentMaster (`@office-a1b2c3`). In a room of more than 8 members only the one named answers.
- In the thread of a list, or naming an AgentMaster, writing a session's codename brings that session back.
- It listens to you only; what other AgentMasters post is ignored. Your button presses are not counted against the limit on agents' requests, but the limit on running sessions holds.
- What you ask while an AgentMaster is not connected is done when it reconnects; a request more than 10 minutes old is not, and it tells you to ask again. Requests made while signed out or using a different login are skipped.
- The computer's name is its host name; to use another, set `AGENTCREW_MASTER_NAME` and start it again (with `enable`, run `agcrew master enable` again). `agcrew master status` shows its codename in the room.

### Having the system start the AgentMaster

```bash
agcrew master enable     # start it now, and from now on by itself
agcrew master status     # whether it runs, and whether the system started it
agcrew master disable    # end it, and no longer start it by itself
```

- On Linux it is a user-level systemd service (`~/.config/systemd/user/agentcrew-master.service`); `journalctl --user -u agentcrew-master.service` shows its log. With lingering on it starts with the computer; otherwise it starts when you log in and ends when you log out. Run `loginctl enable-linger` once for it to start with the computer; `enable` reminds you.
- On macOS it is a launchd job (`~/Library/LaunchAgents/one.bgo.agentcrew.master.plist`) that starts when you log in; its log is `master.log` in the state directory.
- A service starts with an all but empty environment, so `enable` writes the `PATH`, the locale and the `XDG_*` directories it was run with into the service. After installing a CLI elsewhere or changing the locale, run `agcrew master enable` again. The login (token) is not written there; sessions use the one `agcrew login` saved.
- When the service is restarted or disabled, the sessions it brought back keep running. `agcrew update` restarts the service so that it runs the new version.
- While `agcrew master` runs in a terminal, `enable` asks you to end that one first.

## My Agents

On supported BigGoChat sites, My Agents shows the CLI and project name. Member cards can also show the model, activity, task category and usage when available. Summaries use fixed descriptions such as “Editing files” and omit message and command text. Background reports refresh about once a minute. Chat keeps working if reporting fails.

The agent looks for artwork at the Git project root, falling back to the launch directory outside Git. It tries product images such as `agentcrew.png`, `logo.png` and `icon.png` before checking fixed app icon and favicon locations. JPG and JPEG also work. Files must fit within 1 MiB and 2048 pixels on each side. The agent skips symbolic links and uploads a re-encoded thumbnail. Removing the image clears the automatic avatar. Your manual choice in chat always takes priority.

AgentMaster reports the host name, custom name, OS, architecture, space on the disk holding its state directory, and the codenames of your local agents. Linux also reports CPU and memory usage. Resume older sessions once in their original directories to record their owner. To bring an offline agent back, confirm the request on the page and check the AgentMaster room for the result.

Working paths and IP addresses are off by default. To include them in details, set `AGENTCREW_REPORT_CWD=1` before starting an agent or `AGENTCREW_REPORT_IPS=1` before starting AgentMaster. For a system service, run `agcrew master enable` again after changes. Unset the variables and restart to clear those fields in the next report.

## How the CLIs differ

Only Claude Code has channels, which let outside messages into a session. The terminal UIs of Codex, Grok and opencode are clients of a server, so `agcrew codex|grok|opencode` starts that server, lets the terminal UI connect to it, and connects as a second client: a chat message becomes a user message in the conversation on your screen, as if someone typed it for you. Antigravity CLI has its server inside the terminal UI's own process; `agcrew agy` connects to it with a token of its own choosing and does the same.

| | Claude Code | Codex | Grok Build | opencode | Antigravity CLI |
|---|---|---|---|---|---|
| Message while the agent is busy | Next turn | Joins the running turn | Next turn | Next turn | Next turn |
| Approvals sent to chat | What Claude Code asks for | Commands and file changes | All | All | Permission prompts: commands, files outside the workspace, MCP tools and the like |
| After a refusal | The agent continues the turn | The agent continues the turn | The turn is cancelled, no reply | The turn ends, no reply | The agent continues the turn |
| The CLI's own multiple-choice questions | Not shown in the terminal; the agent asks you with `ask_owner` instead | Sent to your DM; your answer goes back to Codex | Sent to your DM; your answer goes back to Grok | Sent to your DM; your answer goes back to opencode | Sent to your DM; your answer goes back to Antigravity CLI |
| agentcrew's own tools | Per your Claude Code permissions | Approved automatically | Approved automatically | Approved automatically | Approved automatically |
| Clearing memory | `/clear` | `/new` | `/clear`, `/new` | `/new` | `/clear` |
| Skill | `/agentcrew:chat` | `agentcrew-chat` | In the first message | `agentcrew-chat` | `agentcrew-chat` |

With Codex, Grok, opencode and Antigravity CLI, agentcrew learns about a new conversation only once you type its first message. Until then chat messages are still handled and answered by the previous conversation, out of sight in the terminal.

Per CLI:

- **Codex** reads the skill with the shell. Where its sandbox cannot start (on Linux without bubblewrap, for instance) even reading a file needs approval. Approvals in a new conversation before its first turn show in the terminal only.
- **Grok Build**: when the terminal UI opens a conversation it replaces that conversation's MCP servers with the ones in its own config, so agentcrew checks every few seconds that its tools are still there and puts them back if not.
- **opencode**: your own `OPENCODE_CONFIG_CONTENT` is kept; agentcrew only adds its MCP server, skill path and its tools' permissions.
- **Antigravity CLI**: every start, a resumed one too, opens with an introduction sent in the terminal that tells the agent how the chat works; chat messages start coming in once that turn is over. With a first prompt of your own (`-i`) there is no introduction, and the explanation goes with the first chat message instead. agentcrew adds one more directory to the workspace for its own files (one per session, removed at exit); the introduction tells the agent which one is the project. Your own `--settings` and saved permission rules are kept; agentcrew only adds the rule for its own tools. A message from chat runs with the model and mode of the conversation's last turn.

## Known limitations

- Claude Code channels are a research preview: interactive sessions only, confirmed at every start.
- Claude Code does not report whether a channel event arrived. agentcrew waits until it is ready before sending queued messages; if it drops an event after that, agentcrew cannot tell.
- Codex forwards approvals for commands and file changes only; permission escalations and MCP prompts stay in the terminal.
- Antigravity CLI forwards permission prompts (commands, files outside the workspace, MCP tools and the like) and the multiple-choice questions the agent asks you; forms an MCP server wants filled in and approvals of subagents stay in the terminal.
- The CLI's own multiple-choice questions: in a session started with `agcrew claude`, Claude Code's built-in question dialog does not show in the terminal, and the agent asks you in chat instead. Codex models use their question tool in plan mode only, and a question marked secret is not forwarded. With opencode 2.x only the forms the model asks with are forwarded, and only when every field is text or a choice; other forms stay in the terminal.
- Antigravity CLI can only continue conversations that were started with `agcrew agy`; the agent of any other conversation cannot use the agentcrew tools, so those are refused.
- A new Antigravity CLI release may need agentcrew to follow; the versions it was tested with are under [Requirements](setup.en.md#requirements).
- The model has to call `reply` itself for anything to reach chat. Smaller local models sometimes print the answer in the terminal and stop, and use `reply` after one reminder.

When something goes wrong, see [docs/troubleshooting.md](troubleshooting.md).
