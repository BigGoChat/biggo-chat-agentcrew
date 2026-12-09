package bridge

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/chat"
)

const voiceTimeout = 15 * time.Minute

// A transcription update carries the full post even if the original
// posted event was missed. Route its first delivery through the same
// author and addressing checks as any other post. Call with deliverMu held.
func (b *Bridge) deliverVoiceUpdate(ctx context.Context, post *chat.Post, kind string) bool {
	status, _ := post.VoiceTranscript()
	switch status {
	case "pending", "done", "empty", "failed", "skipped":
	default:
		return false
	}
	if b.state.handled(post.ChannelID, post.ID, post.CreateAt) {
		if status != "pending" {
			b.state.amendUnseen(post, false)
		}
		return false
	}
	b.routeVoice(ctx, post, kind)
	return true
}

func (b *Bridge) routeVoice(ctx context.Context, post *chat.Post, kind string) {
	// Edited events can omit channel_type.
	if kind == "" {
		b.mu.Lock()
		kind = b.channelKind[post.ChannelID]
		b.mu.Unlock()
	}
	if kind == "" {
		channel, err := b.client.GetChannel(ctx, post.ChannelID)
		if err != nil {
			b.opt.Log("checking voice message channel %s: %v", post.ChannelID, err)
			if code := chat.StatusOf(err); code == http.StatusNotFound || code == http.StatusForbidden {
				b.discardPost(post)
			} else if err := b.state.waitForVoice(post, "", nil); err != nil {
				b.opt.Log("saving voice message for retry: %v", err)
			}
			return
		}
		kind = channel.Type
	}
	if kind != "G" && kind != "D" {
		b.discardPost(post)
		return
	}
	b.deliver(ctx, post, kind)
}

// A missing post or loss of access also withdraws any room placeholder.
func (b *Bridge) discardPost(post *chat.Post) {
	b.state.amendUnseen(post, true)
	if err := b.state.seen(post.ChannelID, post.ID, post.CreateAt, false); err != nil {
		b.opt.Log("saving state failed: %v", err)
	}
}

func (b *Bridge) readWaitingVoice(ctx context.Context, id string, wait voiceWait) *chat.Post {
	post, err := b.client.GetPost(ctx, id)
	if err != nil {
		switch chat.StatusOf(err) {
		case http.StatusNotFound, http.StatusForbidden:
			return &chat.Post{ID: id, ChannelID: wait.ChannelID, CreateAt: wait.At, DeleteAt: 1}
		}
		b.opt.Log("checking pending voice message %s: %v", id, err)
		return nil
	}
	if post.ID != id || post.ChannelID != wait.ChannelID {
		return nil
	}
	return post
}

// Retry unknown channel types on the next heartbeat. For a known pending
// transcription, the socket normally supplies the result before the deadline.
func (b *Bridge) expireVoices(ctx context.Context) {
	for id, wait := range b.state.voiceWaits() {
		if wait.ChannelType != "" && time.Since(time.UnixMilli(wait.At)) < voiceTimeout {
			continue
		}
		post := b.readWaitingVoice(ctx, id, wait)
		if post == nil {
			continue
		}
		b.incoming(ctx, heldPost{"voice_retry", post, wait.ChannelType})
	}
}

func postBody(post *chat.Post) string {
	status, transcript := post.VoiceTranscript()
	var voice string
	switch status {
	case "done":
		if strings.TrimSpace(transcript) != "" {
			voice = "[Voice transcript]\n" + transcript
			break
		}
		fallthrough
	case "empty", "failed", "skipped":
		voice = "[No voice transcript available]"
	default:
		return post.Message
	}
	if post.Message == "" {
		return voice
	}
	return post.Message + "\n\n" + voice
}
