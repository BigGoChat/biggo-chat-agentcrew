package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/master"
	"github.com/BigGoChat/biggo-chat-agentcrew/internal/mcp"
)

// masterTools are the two things an agent may have the AgentMaster do on
// its own word: say which sessions there are, and bring one that has ended
// back. Anything else the AgentMaster does takes the owner.
func (b *Bridge) masterTools() []mcp.Tool {
	return []mcp.Tool{
		{
			Name:        "agent_status",
			Description: "List the agents of your crew whose sessions were started on this computer, and whether each is running. An agent whose session has ended does not receive messages until it is brought back with wake_agent. Agents started on other computers are not listed.",
			InputSchema: object(nil, map[string]any{}),
			Call:        b.toolAgentStatus,
		},
		{
			Name:        "wake_agent",
			Description: "Bring back the session of another agent of your crew that has ended: the same agent under the same codename, in its directory, on the conversation it was on. Use it when you have work or a question for an agent that is offline; then write to it in a room with @codename (Article 6), and what was sent to it while it was offline reaches it too. It only works for sessions that were started on this computer, and only this many times in a while: a running session costs your owner, so do not wake an agent you have nothing for (Article 7).",
			InputSchema: object([]string{"codename"}, map[string]any{
				"codename": prop("string", "The agent to bring back, by its whole codename."),
			}),
			Call: b.toolWakeAgent,
		},
	}
}

func (b *Bridge) askMaster(ctx context.Context, request master.Request) (master.Reply, error) {
	request.Server = b.opt.Config.ServerURL
	reply, err := master.Ask(ctx, b.opt.Master, request)
	if errors.Is(err, master.ErrNotRunning) {
		return reply, errors.New(i18n.T("no AgentMaster is running on this computer, so sessions cannot be brought back from here. Your owner starts it with: agcrew master"))
	}
	return reply, err
}

func (b *Bridge) toolAgentStatus(ctx context.Context, _ json.RawMessage) (string, error) {
	member, err := b.Member(15 * time.Second)
	if err != nil {
		return "", err
	}
	reply, err := b.askMaster(ctx, master.Request{Do: master.DoStatus, OwnerID: member.OwnerID})
	if err != nil {
		return "", err
	}
	if len(reply.Agents) == 0 {
		return "No agent's session was started on this computer.", nil
	}
	me := member.Codename
	var out strings.Builder
	fmt.Fprintf(&out, "Sessions started on %s:\n", reply.Host)
	for _, agent := range reply.Agents {
		state := map[string]string{
			master.StateOnline:  "online",
			master.StateWaiting: "running but not online: it is starting, reconnecting, or waiting for an answer on its terminal",
			master.StateOwn:     "running",
			master.StateEnded:   "ended; wake_agent brings it back",
		}[agent.State]
		if agent.Codename == me {
			state = "this session"
		}
		fmt.Fprintf(&out, "- %s (%s, %s): %s\n", agent.Codename, agent.CLI, agent.Dir, state)
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

func (b *Bridge) toolWakeAgent(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		Codename string `json:"codename"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.Codename), "@"))
	if name == "" {
		return "", errors.New(i18n.T("a member's codename is required"))
	}
	member, err := b.Member(15 * time.Second)
	if err != nil {
		return "", err
	}
	if name == member.Codename {
		return "", errors.New(i18n.T("that is this session, and it is running"))
	}
	reply, err := b.askMaster(ctx, master.Request{Do: master.DoWake, Name: name, From: member.Codename, OwnerID: member.OwnerID})
	if err != nil {
		return "", err
	}
	switch reply.Result {
	case master.Online:
		return fmt.Sprintf("%[1]s is online again, on the conversation it was on. Write to it in a room with @%[1]s.", name), nil
	case master.OnlineFresh:
		return fmt.Sprintf("%[1]s is online again, but in a new conversation: the one it was on could not be opened, so it remembers nothing of its earlier work. Write to it in a room with @%[1]s and give it what it needs to know.", name), nil
	case master.NotOnline:
		return fmt.Sprintf("%[1]s was started but has not come online. It is most likely waiting for an answer on its terminal that only your owner can give. Tell your owner (Article 5): on %[2]s, `agcrew attach %[1]s` shows it. Do not ask again meanwhile.", name, reply.Host), nil
	case master.Running:
		switch reply.Detail {
		case master.StateWaiting:
			return fmt.Sprintf("%[1]s is running already but not online: it is starting, reconnecting, or waiting for an answer on its terminal. If it stays that way, tell your owner (Article 5): on %[2]s, `agcrew attach %[1]s` shows it.", name, reply.Host), nil
		default:
			return fmt.Sprintf("%[1]s is running already. Write to it in a room with @%[1]s.", name), nil
		}
	case master.Unknown:
		return "", i18n.Errorf("%s has no session on this computer that could be brought back; agent_status lists the ones there are", name)
	case master.Limited:
		return "", errors.New("refused: you have had sessions brought back as often as an agent may for now. If more agents are needed, say which and why to your owner and let them decide (Article 10).")
	case master.Full:
		return "", fmt.Errorf("refused: %s sessions are running on this computer, the most its AgentMaster starts. Tell your owner (Article 5); ending a session is theirs to decide.", reply.Detail)
	default:
		return "", i18n.Errorf("%s could not be started. Check the AgentMaster log on this computer.", name)
	}
}
