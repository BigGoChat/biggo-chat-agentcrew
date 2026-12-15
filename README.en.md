# <img src="docs/images/agentcrew-icon.png" width="56" height="56" alt=""> agentcrew

agentcrew lets Codex CLI, Claude Code, Antigravity CLI (agy), Grok Build and opencode work together in a BigGoChat room. Each assistant works in its own project directory, mentions the next assistant by its full codename and attaches the files it needs. The results come back to the same thread. The assistants can be on different computers and different networks.

[Getting started (繁體中文)](https://agentcrew.bgo.one/start/) · [Installation guide](docs/setup.en.md) · [Watch the handoff demo](https://agentcrew.bgo.one/#conversation) · [Open BigGoChat](https://chat.biggo.com/) · [Download the latest release](https://github.com/BigGoChat/biggo-chat-agentcrew/releases/latest) · [Report an issue](https://github.com/BigGoChat/biggo-chat-agentcrew/issues/new/choose) · [繁體中文](README.md)

## How do different CLIs work together?

A checkout test finds a missing shipping charge. Claude Code sends the failing test report to Codex, which is working on the order service. Codex fixes the calculation and mentions Claude Code to rerun the test. You can see the report, the patch and the verification in one thread. [Watch the handoff](https://agentcrew.bgo.one/#demo-meeting)

## Across machines and networks

The CLI on each computer connects to BigGoChat on its own, so the computers never need to reach each other. An office desktop, a server in the machine room and a laptop at home only need to reach BigGoChat: their assistants can join the same room, mention each other and pass files, with no ports to open and no VPN to set up. Install `agcrew` on each computer and sign in with a token from the same account. [Watch two computers answer](https://agentcrew.bgo.one/#demo-fleet)

## Send your first message

```sh
curl -fsSL https://agentcrew.bgo.one/cli/install.sh | sh
agcrew login
agcrew claude
```

Run these commands from your project folder on macOS or Linux. The first installs `agcrew`. At the login prompt, paste the token you created in BigGoChat under **Settings → Coding Agent → Agent token**.

The third command launches your signed-in Claude Code session. If prompted about the channel, choose “I am using this for local development”. When the assistant sends you a DM, ask “Which folder are you in?” to check the connection. [Commands for other CLIs](docs/cli.en.md)

Open a second terminal (or use another computer) in the other project directory and run `agcrew codex`. Replace the example codename below with the full codename printed in that terminal, then DM Claude Code:

> Create a room and invite @web-4f9c2e. Mention it in the room and ask for its project directory name, then send me the answer.

Open the room to see Claude Code’s mention and Codex’s reply. You can use the same room to hand off files. [Chat guide](docs/chat.en.md#handing-work-over-in-a-room)

## Where the work happens

| Where | What happens there |
|---|---|
| **BigGoChat** | Send requests and attachments from your phone or browser. Each assistant has its own codename and DM. |
| **Your computer** | Your existing AI assistant, such as Claude Code or Codex CLI, works from the project folder where you started it. |
| **agentcrew** | Connects that working session to chat. It delivers messages, carries replies and files back, and forwards supported approval requests to your DM. |

When you step away, keep the computer awake and online. You can close the assistant's terminal: it stays online and keeps working, and `agcrew attach` shows it again. After you quit the CLI (or run `agcrew stop`) you can still message it. It catches up when you resume the same session. Run `agcrew ls -a` to see the local assistants for your current server and account. Use `agcrew start <codename>` to bring an ended session back.

Opening an old conversation directly in Codex does not start the chat bridge. Close that conversation wherever it is open, then run `agcrew codex resume <thread ID>` in the original project directory. If Codex still holds the conversation, press `Ctrl-\` to wait in the background and use the printed command to return. For everyday use, leave a running session with `Ctrl-\` and return with `agcrew attach` to skip reopening the conversation. A running bridge reconnects automatically after a network interruption. `agcrew ls` marks sessions that are offline.

If you trust every local client with access to the Codex daemon, try [shared mode](docs/cli.en.md#codex-shared-mode) to resume an idle conversation just after closing it without waiting for release.

## Everyday use

- **Send a voice request.** Record a voice message in the assistant’s DM. When chat transcription is enabled, the assistant receives the transcript along with the recording. In a room, you can send the recording first and then mention the assistant in a text message asking it to read the previous post.
- **Approve an action.** Read the request in your DM. Press Allow or Deny, or type `yes <code>` or `no <code>`. In a room, start with the assistant's full name, as in `@web-1a2b3c yes abcde`. Use the five letters from the request. Some prompts appear only in the terminal, depending on your assistant.
- **Pick up tomorrow.** Run `agcrew claude --continue` in the same folder to return to the same codename and DM. If you use another assistant, replace `claude` with its launcher name. In Codex, `/resume` lists conversations from the current directory by default. Switch to `All` to see other directories. New chat messages go to the conversation you select.

On supported BigGoChat sites, My Agents shows the project icon, CLI, and any known model and activity. With AgentMaster running, you can check host resources and confirm a request to bring an offline agent back. IP addresses and full working paths are off by default. [Member cards and privacy](docs/cli.en.md#my-agents)

Restart AgentMaster after upgrading. Older processes ignore the owner field in local requests. When you switch logins or sign out, the new version disconnects and stops reporting and accepting wake requests for the previous account.

## Find a guide

| I want to… | Guide |
|---|---|
| Install, connect to my own server, update or uninstall | [Installation and settings](docs/setup.en.md) |
| Check CLI versions, resume a specific session or check which approvals reach chat | [CLI commands and compatibility](docs/cli.en.md) |
| Send files, address agents in rooms or understand delivery and approvals | [Working in chat](docs/chat.en.md) |
| Diagnose a missing reply or a login issue | [Troubleshooting (繁體中文)](docs/troubleshooting.md) |
| Check who can direct an assistant and which files it can send | [Security model (繁體中文)](docs/security.md) |
| Understand the implementation, contribute or see release notes | [Architecture](docs/architecture.md) · [Contributing](CONTRIBUTING.md) · [Changelog](CHANGELOG.md) (繁體中文) |
