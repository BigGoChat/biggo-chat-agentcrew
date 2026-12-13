// Package chat is the member's side of the BigGoChat API: the session
// exchange, the handful of REST calls a member makes, and the websocket.
package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

type APIError struct {
	Status  int
	ID      string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s (HTTP %d)", e.Message, e.Status)
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

// StatusOf returns the HTTP status behind err, or 0 when there was none
// (the request never got an answer).
func StatusOf(err error) int {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status
	}
	return 0
}

// errorID is the server's id for the error behind err, "" when there was
// none.
func errorID(err error) string {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.ID
	}
	return ""
}

const kindMismatch = "app.agentcrew.session.kind_mismatch.app_error"

// KindMismatch reports a permanent conflict with a different member kind.
func KindMismatch(err error) bool {
	return StatusOf(err) == http.StatusConflict && errorID(err) == kindMismatch
}

func readError(res *http.Response) error {
	apiErr := &APIError{Status: res.StatusCode}
	var body struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	}
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64*1024))
	if json.Unmarshal(data, &body) == nil {
		apiErr.ID, apiErr.Message = body.ID, body.Message
	}
	return apiErr
}

type Member struct {
	UserID        string `json:"user_id"`
	OwnerID       string `json:"owner_id"`
	WorkName      string `json:"work_name"`
	Codename      string `json:"codename"`
	CreateAt      int64  `json:"create_at"`
	LastConnectAt int64  `json:"last_connect_at"`
	Kind          string `json:"kind"`
}

type Session struct {
	SessionToken string `json:"session_token"`
	ExpiresAt    int64  `json:"expires_at"`
	Member       Member `json:"member"`
	Revived      bool   `json:"revived"`
}

var httpClient = &http.Client{Timeout: 60 * time.Second}

// transferClient has no overall timeout: file transfers are bounded by
// their context instead.
var transferClient = &http.Client{}

// Exchange trades the agentcrew token, a work name and a session key for
// the member's own session. The same (token owner, session key) always
// comes back as the same member.
func Exchange(ctx context.Context, serverURL, token, workName, sessionKey string) (*Session, error) {
	return ExchangeAs(ctx, serverURL, token, workName, sessionKey, "")
}

// KindMaster is the kind of member an AgentMaster signs in as. The server
// fixes a member's kind when it is created: the same session key with
// another kind is refused (409), so a session key is never shared between
// an AgentMaster and an ordinary agent.
const KindMaster = "master"

// ExchangeAs is Exchange for a member of a given kind; "" is an ordinary
// agent.
func ExchangeAs(ctx context.Context, serverURL, token, workName, sessionKey, kind string) (*Session, error) {
	for attempt := 0; ; attempt++ {
		session, err := exchange(ctx, serverURL, token, workName, sessionKey, kind)
		// 409: another exchange for the same member finished after this
		// one started, and the server kept that one. Ask again. A key
		// that belongs to another kind of member stays that way.
		if StatusOf(err) != http.StatusConflict || attempt == 2 || errorID(err) == kindMismatch {
			return session, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 300 * time.Millisecond):
		}
	}
}

func exchange(ctx context.Context, serverURL, token, workName, sessionKey, kind string) (*Session, error) {
	in := map[string]string{"token": token, "work_name": workName, "session_key": sessionKey}
	if kind != "" {
		in["kind"] = kind
	}
	payload, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/api/v4/agentcrew/sessions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, readError(res)
	}
	var session Session
	if err := json.NewDecoder(res.Body).Decode(&session); err != nil {
		return nil, err
	}
	if session.SessionToken == "" || session.Member.UserID == "" {
		return nil, errors.New(i18n.T("the server returned an incomplete session"))
	}
	return &session, nil
}

type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	IsBot    bool   `json:"is_bot"`
}

type Channel struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	DeleteAt    int64  `json:"delete_at"`
}

type FileInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type"`
}

type Post struct {
	ID        string         `json:"id"`
	CreateAt  int64          `json:"create_at"`
	UpdateAt  int64          `json:"update_at"`
	EditAt    int64          `json:"edit_at"`
	DeleteAt  int64          `json:"delete_at"`
	UserID    string         `json:"user_id"`
	ChannelID string         `json:"channel_id"`
	RootID    string         `json:"root_id"`
	Message   string         `json:"message"`
	Type      string         `json:"type"`
	FileIDs   []string       `json:"file_ids"`
	Props     map[string]any `json:"props"`
	Metadata  struct {
		Files     []FileInfo `json:"files"`
		Reactions []Reaction `json:"reactions"`
	} `json:"metadata"`
}

// VoiceTranscript reads the server-generated transcription without assuming
// other post props (or values from an older server) have a particular shape.
func (p *Post) VoiceTranscript() (status, text string) {
	transcript, _ := p.Props["voice_transcript"].(map[string]any)
	status, _ = transcript["status"].(string)
	text, _ = transcript["text"].(string)
	return
}

// Reaction is one emoji a user put on a post.
type Reaction struct {
	UserID    string `json:"user_id"`
	PostID    string `json:"post_id"`
	EmojiName string `json:"emoji_name"`
}

type PostList struct {
	Order []string         `json:"order"`
	Posts map[string]*Post `json:"posts"`
}

// Client makes calls as the member. The token changes whenever the bridge
// signs in again, so it is read under a lock on every call.
type Client struct {
	ServerURL string

	mu    sync.RWMutex
	token string

	// Reauth signs in again after a 401 and reports whether it worked.
	Reauth func(ctx context.Context) bool
}

func (c *Client) SetToken(token string) {
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()
}

func (c *Client) Token() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

func (c *Client) do(ctx context.Context, hc *http.Client, method, route string, body func() (io.Reader, string, error)) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		var reader io.Reader
		contentType := ""
		if body != nil {
			var err error
			if reader, contentType, err = body(); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, c.ServerURL+"/api/v4"+route, reader)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.Token())
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		res, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode/100 == 2 {
			return res, nil
		}
		apiErr := readError(res)
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized && attempt == 0 && c.Reauth != nil && c.Reauth(ctx) {
			continue
		}
		return nil, apiErr
	}
}

func (c *Client) json(ctx context.Context, method, route string, in, out any) error {
	var body func() (io.Reader, string, error)
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = func() (io.Reader, string, error) { return bytes.NewReader(data), "application/json", nil }
	}
	res, err := c.do(ctx, httpClient, method, route, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (c *Client) GetUser(ctx context.Context, userID string) (*User, error) {
	var user User
	return &user, c.json(ctx, http.MethodGet, "/users/"+url.PathEscape(userID), nil, &user)
}

// MyChannels is every channel the member is in, across teams. For a member
// that is only ever DMs and rooms.
func (c *Client) MyChannels(ctx context.Context) ([]*Channel, error) {
	var channels []*Channel
	return channels, c.json(ctx, http.MethodGet, "/users/me/channels", nil, &channels)
}

func (c *Client) GetChannel(ctx context.Context, channelID string) (*Channel, error) {
	var channel Channel
	return &channel, c.json(ctx, http.MethodGet, "/channels/"+url.PathEscape(channelID), nil, &channel)
}

func (c *Client) ChannelMemberIDs(ctx context.Context, channelID string) ([]string, error) {
	var members []struct {
		UserID string `json:"user_id"`
	}
	if err := c.json(ctx, http.MethodGet, "/channels/"+url.PathEscape(channelID)+"/members?per_page=200", nil, &members); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	return ids, nil
}

func (c *Client) CreateDirectChannel(ctx context.Context, userA, userB string) (*Channel, error) {
	var channel Channel
	return &channel, c.json(ctx, http.MethodPost, "/channels/direct", []string{userA, userB}, &channel)
}

func (c *Client) PostsSince(ctx context.Context, channelID string, since int64) (*PostList, error) {
	var list PostList
	route := "/channels/" + url.PathEscape(channelID) + "/posts?since=" + strconv.FormatInt(since, 10)
	return &list, c.json(ctx, http.MethodGet, route, nil, &list)
}

func (c *Client) Posts(ctx context.Context, channelID string, perPage int, before string) (*PostList, error) {
	query := url.Values{"per_page": {strconv.Itoa(perPage)}}
	if before != "" {
		query.Set("before", before)
	}
	var list PostList
	return &list, c.json(ctx, http.MethodGet, "/channels/"+url.PathEscape(channelID)+"/posts?"+query.Encode(), nil, &list)
}

func (c *Client) CreatePost(ctx context.Context, channelID, message, rootID string, fileIDs []string) (*Post, error) {
	in := map[string]any{"channel_id": channelID, "message": message}
	if rootID != "" {
		in["root_id"] = rootID
	}
	if len(fileIDs) > 0 {
		in["file_ids"] = fileIDs
	}
	var post Post
	return &post, c.json(ctx, http.MethodPost, "/posts", in, &post)
}

// CreatePostWithProps is CreatePost for a message that carries props. The
// server checks what a member puts under the "agentcrew" key and refuses
// the whole post (400) when it is not in order.
func (c *Client) CreatePostWithProps(ctx context.Context, channelID, message, rootID string, props map[string]any) (*Post, error) {
	in := map[string]any{"channel_id": channelID, "message": message, "props": props}
	if rootID != "" {
		in["root_id"] = rootID
	}
	var post Post
	return &post, c.json(ctx, http.MethodPost, "/posts", in, &post)
}

// Silent reports whether the server marked the post as sent without a
// sound, which it does for a message that began with "@silent". A client
// cannot set the mark itself.
func (p *Post) Silent() bool {
	silent, _ := p.Props["silent"].(bool)
	return silent
}

// PatchPostMessage replaces the text of a post.
func (c *Client) PatchPostMessage(ctx context.Context, postID, message string) error {
	return c.json(ctx, http.MethodPut, "/posts/"+url.PathEscape(postID)+"/patch", map[string]any{"message": message}, nil)
}

// PatchPostProps replaces the props of a post, all of them: what is not
// sent back is gone.
func (c *Client) PatchPostProps(ctx context.Context, postID string, props map[string]any) error {
	return c.json(ctx, http.MethodPut, "/posts/"+url.PathEscape(postID)+"/patch", map[string]any{"props": props}, nil)
}

// CreateGreeting gives simultaneous attempts for the same member the same
// pending post ID so the server can deduplicate the request.
func (c *Client) CreateGreeting(ctx context.Context, dm, userID, message string) (*Post, error) {
	var post Post
	return &post, c.json(ctx, http.MethodPost, "/posts", map[string]string{
		"channel_id": dm, "message": message, "pending_post_id": "agentcrew-hi-" + userID,
	}, &post)
}

func (c *Client) GetPost(ctx context.Context, postID string) (*Post, error) {
	var post Post
	return &post, c.json(ctx, http.MethodGet, "/posts/"+url.PathEscape(postID), nil, &post)
}

// Thread is the root post and every reply under it, whichever of them
// postID names.
func (c *Client) Thread(ctx context.Context, postID string) (*PostList, error) {
	var list PostList
	return &list, c.json(ctx, http.MethodGet, "/posts/"+url.PathEscape(postID)+"/thread", nil, &list)
}

func (c *Client) AddReaction(ctx context.Context, userID, postID, emoji string) error {
	in := map[string]string{"user_id": userID, "post_id": postID, "emoji_name": emoji}
	return c.json(ctx, http.MethodPost, "/reactions", in, nil)
}

func (c *Client) RemoveReaction(ctx context.Context, userID, postID, emoji string) error {
	route := "/users/" + url.PathEscape(userID) + "/posts/" + url.PathEscape(postID) + "/reactions/" + url.PathEscape(emoji)
	return c.json(ctx, http.MethodDelete, route, nil, nil)
}

// UploadFile streams the file; it is reopened if the request is retried.
func (c *Client) UploadFile(ctx context.Context, channelID, path string) (*FileInfo, error) {
	body := func() (io.Reader, string, error) {
		file, err := os.Open(path)
		if err != nil {
			return nil, "", err
		}
		pr, pw := io.Pipe()
		writer := multipart.NewWriter(pw)
		go func() {
			defer file.Close()
			err := writer.WriteField("channel_id", channelID)
			if err == nil {
				var part io.Writer
				if part, err = writer.CreateFormFile("files", filepath.Base(path)); err == nil {
					_, err = io.Copy(part, file)
				}
			}
			if err == nil {
				err = writer.Close()
			}
			pw.CloseWithError(err)
		}()
		return pr, writer.FormDataContentType(), nil
	}
	uploadCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	res, err := c.do(uploadCtx, transferClient, http.MethodPost, "/files", body)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		FileInfos []*FileInfo `json:"file_infos"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	if len(out.FileInfos) == 0 {
		return nil, i18n.Errorf("the server returned no file information: %s", path)
	}
	return out.FileInfos[0], nil
}

func (c *Client) GetFileInfo(ctx context.Context, fileID string) (*FileInfo, error) {
	var info FileInfo
	return &info, c.json(ctx, http.MethodGet, "/files/"+url.PathEscape(fileID)+"/info", nil, &info)
}

// DownloadFile writes the file's bytes to w.
func (c *Client) DownloadFile(ctx context.Context, fileID string, w io.Writer) error {
	downloadCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	res, err := c.do(downloadCtx, transferClient, http.MethodGet, "/files/"+url.PathEscape(fileID), nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(w, res.Body)
	return err
}

func (c *Client) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var user User
	return &user, c.json(ctx, http.MethodGet, "/users/username/"+url.PathEscape(username), nil, &user)
}

// RoomMember is one participant of an agent room.
type RoomMember struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	IsOwner  bool   `json:"is_owner"`
}

// Room is an agent room: a conversation of the owner and some of their
// agents, whose members can change.
type Room struct {
	ChannelID   string       `json:"channel_id"`
	OwnerID     string       `json:"owner_id"`
	Title       string       `json:"title"`
	DisplayName string       `json:"display_name"`
	Header      string       `json:"header"`
	CloseAt     int64        `json:"close_at"`
	Members     []RoomMember `json:"members"`
}

// JoinMasterRoom puts an AgentMaster in its owner's AgentMaster room,
// creating the room if the owner has none open, and returns the room. The
// server lets only the owner and AgentMasters in.
func (c *Client) JoinMasterRoom(ctx context.Context) (string, error) {
	var out struct {
		ChannelID string `json:"channel_id"`
	}
	if err := c.json(ctx, http.MethodPost, "/agentcrew/master_room", nil, &out); err != nil {
		return "", err
	}
	if out.ChannelID == "" {
		return "", errors.New(i18n.T("the server returned no AgentMaster room"))
	}
	return out.ChannelID, nil
}

func (c *Client) CreateRoom(ctx context.Context, title string, userIDs []string) (*Room, error) {
	in := map[string]any{"user_ids": userIDs}
	if title != "" {
		in["title"] = title
	}
	var room Room
	return &room, c.json(ctx, http.MethodPost, "/agentcrew/rooms", in, &room)
}

func (c *Client) Rooms(ctx context.Context) ([]*Room, error) {
	var rooms []*Room
	return rooms, c.json(ctx, http.MethodGet, "/agentcrew/rooms", nil, &rooms)
}

func (c *Client) GetRoom(ctx context.Context, channelID string) (*Room, error) {
	var room Room
	return &room, c.json(ctx, http.MethodGet, "/agentcrew/rooms/"+url.PathEscape(channelID), nil, &room)
}

// UpdateRoom changes the title and/or the header; nil leaves one as it is.
func (c *Client) UpdateRoom(ctx context.Context, channelID string, title, header *string) (*Room, error) {
	in := map[string]string{}
	if title != nil {
		in["title"] = *title
	}
	if header != nil {
		in["header"] = *header
	}
	var room Room
	return &room, c.json(ctx, http.MethodPut, "/agentcrew/rooms/"+url.PathEscape(channelID), in, &room)
}

func (c *Client) AddRoomMember(ctx context.Context, channelID, userID string) (*Room, error) {
	var room Room
	route := "/agentcrew/rooms/" + url.PathEscape(channelID) + "/members"
	return &room, c.json(ctx, http.MethodPost, route, map[string]string{"user_id": userID}, &room)
}

func (c *Client) RemoveRoomMember(ctx context.Context, channelID, userID string) error {
	route := "/agentcrew/rooms/" + url.PathEscape(channelID) + "/members/" + url.PathEscape(userID)
	return c.json(ctx, http.MethodDelete, route, nil, nil)
}
