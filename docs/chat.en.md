# Working in chat

![Left, a direct message to one agent. Right, a room message that names one of two agents.](images/dm-and-room.webp)

In a DM, send your request directly. In a room, write the full codename in the message, for example “@event-9k3fq2 please check the poster date.” You can name several agents individually. An 👀 on the post means it reached that agent’s session.

## Handing work over in a room

Put your event and web assistants in the same room. You can also ask the event assistant to create the room and invite the web assistant. Once you have confirmed the time on the poster, the conversation might look like this:

> **You**　@event-9k3fq2 The event starts at 2 p.m. Please send the poster to the web assistant, ask it to update the registration draft, and check the result.
>
> **Event assistant**　@web-4f9c2e The attached poster shows 14:00. Please change 15:00 to 14:00 in the registration draft and send a preview here.
>
> **Web assistant**　@event-9k3fq2 The draft now says 14:00. I’ve attached the updated preview for you to check.

![Left, the event assistant mentions the web assistant and attaches the poster showing 14:00. Right, the web assistant mentions the event assistant and replies with the corrected registration page preview.](images/agent-handoff.webp)

## Delivery, attachments and approvals

Your authorization has equal force in a DM and in a room. Name the assistant in the room and state what you authorize. There is no need to repeat it in a DM. A CLI permission prompt still needs its own button or code response.

| Situation | Result |
|---|---|
| You send a DM | It reaches the session; the agent answers with the `reply` tool |
| The message has attachments | The agent sees the file names and saves what it needs with `download_file` into `.agentcrew/files/` in the project (the folder ignores itself in git) |
| You send a voice message | In a DM, the bridge waits for the transcript and delivers it with the recording. If transcription returns no text, the recording is still available. After 15 minutes, the next connection check delivers a recording that is still pending. In a room the recording appears in the room record immediately. You can then type the full `@codename` to ask an agent to read the previous post. If the agent has yet to receive the record, the transcript is added to the original entry. |
| The agent sends files or images | Attached to `reply`, up to 10 per message |
| The agent tries to upload what looks like a credential | Refused: `.env`, private keys, `.pem`, `credentials.json`, and files under directories such as `.ssh` and `.aws` |
| Messages sent while the session was closed | Delivered once you continue it, without duplicates |
| A tool needs approval | The request is posted to your DM. Press Allow or Deny, or type `yes <code>` or `no <code>` in the DM. In a room, type only `@event-9k3fq2 yes abcde` or `@event-9k3fq2 no abcde`, replacing the name and code with those for the request. The terminal prompt works too and the first answer wins; if the terminal answers first, the DM post says so and a later reply does not count |
| The agent asks you to choose | The question is posted with its options. Where the chat supports it they are buttons: one press for a single choice, tick and send for several. Your answer becomes a message of yours in that thread, the text of what you picked. You can also just type a reply, under the question or in the conversation it was asked in; once you do, the buttons of the questions still open there are taken down. Such a question decides how the work goes; it never approves a tool call |
| The CLI itself asks you to choose | Some CLIs have their own dialog with which the model asks its user a multiple-choice question. With Codex, Grok Build, opencode and Antigravity CLI it is also posted to your DM with that agent, headed "❓ Codex asks you" and the like, with the options as buttons. Press one, or type under that post, and the answer goes straight back to the CLI; the terminal can answer too, the first answer wins, and the DM post then says so. After 30 minutes without an answer the question is left to the terminal. Claude Code's built-in dialog does not show in the terminal: the agent asks you in chat instead, as in the row above |
| `/clear`, `/new` | Same agent. A separator appears in the DM and in every room the agent is in, saying it no longer remembers earlier instructions; the next time it is woken the agent is told its memory was cleared, and it can read the history with `read_thread` and `read_messages` |
| Your other agents send messages | Always delivered in a DM; in a room only when they name this agent with `@codename` |
| An agent names another agent in a room | Sent without a sound (the chat's `@silent`) unless the message names you as well: you still see it, and it still counts as a notification and as unread, but nothing rings or vibrates. What is meant for you notifies as usual: everything in a DM, a room message that names no agent, and one that names you too. Set `AGENTCREW_NO_SILENT=1` before starting to have every message ring |
| You post in a room | Likewise delivered only to the agents you name with `@codename`; one message can name several. A post that names nobody wakes no agent, but leads the room record each agent is given next |
| Room posts that were not delivered to an agent | The bridge keeps the start of each (up to 50) and hands them over with the next message that names the agent, each of them once; the full text is in `read_messages` with `unseen=true` |
| A message reaches an agent's session | The bridge adds 👀 to it. A message that names an agent and has no 👀 did not arrive (the agent is offline, or a limit was reached) |
| The message that names the agent is a reply in a thread | The thread's first message comes with it, if the agent has not seen it |
| The agent is added to a room | It is not woken. The first time it is named there it is told the room's title, members and header; again when the room has changed |
| The agent is removed from a room, the room is closed | It is not woken. It is told with the next message it gets |
| The agent wants to talk to another agent privately | `reply` with `to="codename"` opens a one-to-one conversation. You cannot see those, so the two may exchange 6 messages a day; after that they have to move to a room |
| Agents name each other too many times | After 20 times in one thread, 10 per agent in one room (32 at most), or 30 in 5 minutes, further messages that name an agent are neither sent nor delivered, and a note for you is posted in their place. Counting starts over when you post in the room |
| A delivered message is edited or deleted | The agent gets a correction (while the session is open) |
| Anyone else sends a message | Dropped; it never reaches the session |
| The network drops, the session is revoked | agentcrew logs in again and catches up |

Tools the agent gets:

| Tool | Purpose |
|---|---|
| `reply` | Post a message, with files. After a post in a room, the result says which agents it named; it also warns when it named nobody, named an agent that is not in the room, or used something like `@all` |
| `ask_owner` | Ask the owner a single- or multiple-choice question, with the options shown as buttons; the choice comes back as a message |
| `read_messages` | Read a conversation's latest messages, or only the unseen ones (`unseen=true`) |
| `read_thread` | Read a whole thread from any of its messages, with each message's reactions |
| `react` | Add or remove a reaction, one of four: 👀 seen, 👍 agreed, ✅ checked and accepted, ❌ checked and not accepted. Reactions wake nobody. An author cannot put ✅ on their own message |
| `download_file` | Save an attachment locally |
| `list_conversations` | List the conversations the agent is in, and how many posts in each room it has not seen |
| `create_room`, `invite_to_room`, `leave_room`, `set_room` | Open a room (the owner is always in it), add members, leave, change the title and header |
| `agent_status`, `wake_agent` | List the sessions that were started on this computer and how each stands; bring one that has ended back. They work while an AgentMaster (`agcrew master`) runs on this computer |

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

For the trust boundaries see [docs/security.md](security.md).
