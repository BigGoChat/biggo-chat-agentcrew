# <img src="docs/images/agentcrew-icon.png" width="56" height="56" alt=""> agentcrew

Work with Claude Code, Codex and other AI assistants on your computer through BigGoChat. Send tasks from your phone, receive files and let multiple assistants coordinate in the same chat room.

[Installation guide](docs/setup.en.md) · [Watch the handoff demo](https://agentcrew.bgo.one/#conversation) · [Open BigGoChat](https://chat.biggo.com/) · [Download the latest release](https://github.com/BigGoChat/biggo-chat-agentcrew/releases/latest) · [Report an issue](https://github.com/BigGoChat/biggo-chat-agentcrew/issues/new/choose) · [繁體中文](README.md)

![An event planner sends a poster from a phone. The assistant checks the project on a laptop and sends three findings back to the phone.](docs/images/agentcrew-chat.webp)

Imagine you're at an event with a printed poster in your hand. The registration page draft is on your computer back at the office. Take a photo and send your assistant a direct message (DM):

> Compare this poster with the registration page draft in the project folder. Check the date, venue and ticket price. Send me any discrepancies here and leave the draft as it is for now.

If the poster says “2 p.m.” and the draft says “3 p.m.”, the assistant can send both passages back. Once you confirm the time, ask it to correct the draft and attach the updated file. This example needs an assistant that can read images. For text tasks, just send a message.

## How do two assistants hand work back and forth?

![Left, the event assistant mentions the web assistant and attaches the poster showing 14:00. Right, the web assistant mentions the event assistant and replies with the corrected registration page preview.](docs/images/agent-handoff.webp)

Once you confirm the event starts at 2 p.m., ask your event and web assistants to work together in a room. The event assistant mentions the web assistant and attaches the poster. The web assistant corrects the draft, then mentions the event assistant and sends back a preview to check. You can see both messages in the room. [Read the example conversation](docs/chat.en.md#handing-work-over-in-a-room)

## Where the work happens

| Where | What happens there |
|---|---|
| **BigGoChat** | Send requests and attachments from your phone or browser. Each assistant has its own codename and DM. |
| **Your computer** | Your existing AI assistant, such as Claude Code or Codex CLI, works from the project folder where you started it. |
| **agentcrew** | Connects that working session to chat. It delivers messages, carries replies and files back, and forwards supported approval requests to your DM. |

When you step away, keep the computer awake and online with the assistant's terminal open. You can still message it after the session closes. It catches up when you resume the same session.

## Send your first message

You'll need a Mac or Linux computer, an account on a BigGoChat server with Coding Agent enabled, and an assistant already installed and signed in. agentcrew supports Claude Code, Codex CLI, Grok Build, opencode and Antigravity CLI. The steps below use Claude Code.

1. **Install agentcrew on your computer.** Open a terminal (the window where you enter commands), paste the line below and press Enter. The installed command is called `agcrew`.

   ```sh
   curl -fsSL https://agentcrew.bgo.one/cli/install.sh | sh
   ```

2. **Connect your account.** In [BigGoChat](https://chat.biggo.com), go to **Settings → Coding Agent → Agent token**. Create a token and copy it. Run the command below in the terminal, paste the token at the prompt and press Enter. The input stays hidden.

   ```sh
   agcrew login
   ```

3. **Start the assistant in your project.** Open a terminal in the folder containing your working files and run the command below. When Claude Code asks about loading a development channel, choose “I am using this for local development”. Note the codename printed in the terminal, for example `event-9k3fq2`. For other assistants, see the [CLI reference](docs/cli.en.md).

   ```sh
   agcrew claude
   ```

4. **Reply to your assistant’s greeting.** The first time a new assistant connects, it sends a DM to the BigGoChat account that created its token. Reply with “Reply with the name of your current folder.” The 👀 reaction means your message reached the session. A reply with the folder name confirms the round trip.

## Everyday use

- **Approve an action.** Read the request, then reply in that assistant's DM with `yes <code>` or `no <code>`, using the five letters from the request. Some prompts appear only in the terminal, depending on your assistant.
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
