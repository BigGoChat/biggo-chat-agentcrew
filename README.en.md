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

When you step away, keep the computer awake and online with the assistant's terminal open. You can still message it after the session closes. It catches up when you resume the same session.

## Everyday use

- **Send a voice request.** Record a voice message in the assistant’s DM. When chat transcription is enabled, the assistant receives the transcript along with the recording. In a room, you can send the recording first and then mention the assistant in a text message asking it to read the previous post.
- **Approve an action.** Read the request, then press Allow or Deny under it; where there are no buttons, reply in that assistant's DM with `yes <code>` or `no <code>`, using the five letters from the request. Some prompts appear only in the terminal, depending on your assistant.
- **Pick up tomorrow.** Run `agcrew claude --continue` in the same folder to return to the same codename and DM. If you use another assistant, replace `claude` with its launcher name.

## Find a guide

| I want to… | Guide |
|---|---|
| Install, connect to my own server, update or uninstall | [Installation and settings](docs/setup.en.md) |
| Check CLI versions, resume a specific session or check which approvals reach chat | [CLI commands and compatibility](docs/cli.en.md) |
| Send files, address agents in rooms or understand delivery and approvals | [Working in chat](docs/chat.en.md) |
| Diagnose a missing reply or a login issue | [Troubleshooting (繁體中文)](docs/troubleshooting.md) |
| Check who can direct an assistant and which files it can send | [Security model (繁體中文)](docs/security.md) |
| Understand the implementation, contribute or see release notes | [Architecture](docs/architecture.md) · [Contributing](CONTRIBUTING.md) · [Changelog](CHANGELOG.md) (繁體中文) |
