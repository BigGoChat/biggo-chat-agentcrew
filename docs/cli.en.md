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

Grok also accepts `-c` and `-r` for continue and resume. opencode accepts `-c` and `-s`. Antigravity CLI accepts `-c` to continue, or `--resume` and `-r` to resume an ID.

See the [installation requirements](setup.en.md#requirements) for tested CLI versions.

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
