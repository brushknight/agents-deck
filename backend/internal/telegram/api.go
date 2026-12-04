// Package telegram is the Telegram bridge: messages one Telegram user sends
// or forwards to a bot become one prompt for one agent on the deck. It talks
// to the Bot API over plain HTTPS (long polling, no webhook), so nothing
// listens on the network for it.
package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultBase is the Bot API's address.
const DefaultBase = "https://api.telegram.org"

// MaxDownload is the biggest file the Bot API lets a bot download.
const MaxDownload = 20 << 20

// API is a small Bot API client. The token is part of every URL, so every
// error it returns has the token taken out (Go's own errors quote the URL).
type API struct {
	Base  string // DefaultBase, or a test server
	Token string
	HTTP  *http.Client
}

// ErrUnauthorized: the Bot API refused the token (revoked or mistyped).
var ErrUnauthorized = errors.New("the bot token was refused: make a new one with @BotFather and run agentctl telegram setup")

// ErrTooBig: the Bot API doesn't hand a bot files over MaxDownload.
var ErrTooBig = errors.New("too big for the Bot API")

// retryWait is the first pause between tries; it doubles each time.
var retryWait = time.Second

// retry runs f up to tries times with a growing pause, stopping early on
// errors another try can't fix.
func retry(ctx context.Context, tries int, f func() error) error {
	wait := retryWait
	var err error
	for i := range tries {
		if err = f(); err == nil || errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrTooBig) || ctx.Err() != nil {
			return err
		}
		if i == tries-1 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
	}
	return err
}

// ErrConflict: another program polls this bot, or it has a webhook.
var ErrConflict = errors.New("another program is reading this bot's messages (or it has a webhook): stop it, or make a separate bot")

func (a *API) base() string {
	if a.Base == "" {
		return DefaultBase
	}
	return strings.TrimRight(a.Base, "/")
}

func (a *API) client() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return http.DefaultClient
}

// scrub takes the token out of an error's text.
func (a *API) scrub(err error) error {
	if err == nil || a.Token == "" {
		return err
	}
	if s := err.Error(); strings.Contains(s, a.Token) {
		return errors.New(strings.ReplaceAll(s, a.Token, "<token>"))
	}
	return err
}

type reply struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
}

// call posts a Bot API method with form values and decodes its result.
func (a *API) call(ctx context.Context, method string, v url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base()+"/bot"+a.Token+"/"+method, strings.NewReader(v.Encode()))
	if err != nil {
		return a.scrub(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client().Do(req)
	if err != nil {
		return a.scrub(err)
	}
	defer resp.Body.Close()
	var r reply
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&r); err != nil {
		return fmt.Errorf("telegram %s: HTTP %d, unreadable answer", method, resp.StatusCode)
	}
	if !r.OK {
		switch r.ErrorCode {
		case http.StatusUnauthorized, http.StatusNotFound: // a wrong token answers 404 too
			return ErrUnauthorized
		case http.StatusConflict:
			return ErrConflict
		}
		return a.scrub(fmt.Errorf("telegram %s: %d %s", method, r.ErrorCode, r.Description))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Result, out)
}

// GetMe returns the bot itself: it checks the token.
func (a *API) GetMe(ctx context.Context) (User, error) {
	var u User
	err := a.call(ctx, "getMe", url.Values{}, &u)
	return u, err
}

// GetUpdates waits up to timeout for new messages after offset.
func (a *API) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout+20*time.Second)
	defer cancel()
	v := url.Values{
		"offset":          {strconv.FormatInt(offset, 10)},
		"timeout":         {strconv.Itoa(int(timeout / time.Second))},
		"allowed_updates": {`["message","my_chat_member"]`},
	}
	var ups []Update
	err := a.call(ctx, "getUpdates", v, &ups)
	return ups, err
}

// SendMessage sends plain text to a chat, trying 3 times. It returns the
// message's id, for EditMessageText.
func (a *API) SendMessage(ctx context.Context, chat int64, text string) (int64, error) {
	var m struct {
		ID int64 `json:"message_id"`
	}
	err := retry(ctx, 3, func() error {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return a.call(c, "sendMessage", url.Values{"chat_id": {strconv.FormatInt(chat, 10)}, "text": {text}}, &m)
	})
	return m.ID, err
}

// EditMessageText changes the text of a message the bot sent. The same
// text again isn't an error.
func (a *API) EditMessageText(ctx context.Context, chat, msg int64, text string) error {
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := a.call(c, "editMessageText", url.Values{"chat_id": {strconv.FormatInt(chat, 10)},
		"message_id": {strconv.FormatInt(msg, 10)}, "text": {text}}, nil)
	if err != nil && strings.Contains(err.Error(), "message is not modified") {
		return nil
	}
	return err
}

// Typing shows "typing…" in a chat for about 5 seconds.
func (a *API) Typing(ctx context.Context, chat int64) error {
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return a.call(c, "sendChatAction", url.Values{"chat_id": {strconv.FormatInt(chat, 10)}, "action": {"typing"}}, nil)
}

// ChatMember returns the bot's (or anyone's) status in a chat: creator,
// administrator, member, restricted, left or kicked.
func (a *API) ChatMember(ctx context.Context, chat, user int64) (string, error) {
	var m ChatMember
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := a.call(c, "getChatMember", url.Values{"chat_id": {strconv.FormatInt(chat, 10)}, "user_id": {strconv.FormatInt(user, 10)}}, &m)
	return m.Status, err
}

// MemberCount is how many members a group has, the bot included.
func (a *API) MemberCount(ctx context.Context, chat int64) (int, error) {
	var n int
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := a.call(c, "getChatMemberCount", url.Values{"chat_id": {strconv.FormatInt(chat, 10)}}, &n)
	return n, err
}

// LeaveChat makes the bot leave a group.
func (a *API) LeaveChat(ctx context.Context, chat int64) error {
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return a.call(c, "leaveChat", url.Values{"chat_id": {strconv.FormatInt(chat, 10)}}, nil)
}

// Download saves a file the bot received to dst (0600), trying 3 times. It
// returns the path the Bot API gave the file (for its extension), or
// ErrTooBig for a file over MaxDownload.
func (a *API) Download(ctx context.Context, fileID, dst string) (string, error) {
	var got string
	err := retry(ctx, 3, func() error {
		var err error
		got, err = a.download(ctx, fileID, dst)
		return err
	})
	return got, err
}

func (a *API) download(ctx context.Context, fileID, dst string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var f struct {
		Path string `json:"file_path"`
		Size int64  `json:"file_size"`
	}
	if err := a.call(ctx, "getFile", url.Values{"file_id": {fileID}}, &f); err != nil {
		if strings.Contains(err.Error(), "too big") {
			return "", ErrTooBig
		}
		return "", err
	}
	if f.Path == "" || f.Size > MaxDownload {
		return "", ErrTooBig
	}
	_ = os.Remove(dst) // a try that failed halfway, or a run that crashed
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base()+"/file/bot"+a.Token+"/"+f.Path, nil)
	if err != nil {
		return "", a.scrub(err)
	}
	resp, err := a.client().Do(req)
	if err != nil {
		return "", a.scrub(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, MaxDownload+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > MaxDownload {
		err = ErrTooBig
	}
	if err != nil {
		os.Remove(dst)
		return "", a.scrub(err)
	}
	return f.Path, nil
}

// Update is one getUpdates entry: a message, or the bot's own membership
// in a chat changing (added, removed, made an admin).
type Update struct {
	ID           int64              `json:"update_id"`
	Message      *Message           `json:"message"`
	MyChatMember *ChatMemberUpdated `json:"my_chat_member"`
}

// ChatMemberUpdated: someone (From) changed the bot's membership of Chat.
type ChatMemberUpdated struct {
	Chat Chat       `json:"chat"`
	From User       `json:"from"`
	New  ChatMember `json:"new_chat_member"`
}

// ChatMember is one account's status in a chat.
type ChatMember struct {
	Status string `json:"status"` // creator, administrator, member, restricted, left, kicked
}

// Message is the part of a Telegram message the bridge reads.
type Message struct {
	ID           int64       `json:"message_id"`
	From         *User       `json:"from"`
	Chat         Chat        `json:"chat"`
	Date         int64       `json:"date"`
	Text         string      `json:"text"`
	Caption      string      `json:"caption"`
	MediaGroupID string      `json:"media_group_id"`
	Photo        []PhotoSize `json:"photo"`
	Document     *Document   `json:"document"`
	Video        *Document   `json:"video"`
	Voice        *Document   `json:"voice"`
	Audio        *Document   `json:"audio"`
	VideoNote    *Document   `json:"video_note"`
	Animation    *Document   `json:"animation"`
	Sticker      *Sticker    `json:"sticker"`
	Origin       *Origin     `json:"forward_origin"`
	// Before Bot API 7.0 (still sent by some servers).
	ForwardFrom       *User  `json:"forward_from"`
	ForwardSenderName string `json:"forward_sender_name"`
	ForwardFromChat   *Chat  `json:"forward_from_chat"`
	ForwardDate       int64  `json:"forward_date"`
	// A group that became a supergroup: sent in the old chat (to) and the new one (from).
	MigrateToChatID   int64 `json:"migrate_to_chat_id"`
	MigrateFromChatID int64 `json:"migrate_from_chat_id"`
}

// User is a Telegram account.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// Name is how the account shows: its first and last name, else @username.
func (u *User) Name() string {
	if u == nil {
		return ""
	}
	if n := strings.TrimSpace(u.FirstName + " " + u.LastName); n != "" {
		return n
	}
	if u.Username != "" {
		return "@" + u.Username
	}
	return "someone"
}

// Chat is where a message was sent.
type Chat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"` // private, group, supergroup, channel
	Title string `json:"title"`
}

// PhotoSize is one size of a photo; Telegram sends several, largest last.
type PhotoSize struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FileSize int64  `json:"file_size,omitempty"`
}

// Document is a file sent as a file (also used for video, voice, audio,
// video notes and animations).
type Document struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	FileSize int64  `json:"file_size,omitempty"`
}

// Sticker is a sticker: a static .webp, an animated .tgs or a video .webm.
type Sticker struct {
	FileID     string     `json:"file_id"`
	FileSize   int64      `json:"file_size,omitempty"`
	IsAnimated bool       `json:"is_animated,omitempty"`
	IsVideo    bool       `json:"is_video,omitempty"`
	Emoji      string     `json:"emoji,omitempty"`
	Thumbnail  *PhotoSize `json:"thumbnail,omitempty"`
}

// Origin says who wrote a forwarded message, and when.
type Origin struct {
	Type            string `json:"type"` // user, hidden_user, chat, channel
	Date            int64  `json:"date"`
	SenderUser      *User  `json:"sender_user"`
	SenderUserName  string `json:"sender_user_name"`
	SenderChat      *Chat  `json:"sender_chat"`
	Chat            *Chat  `json:"chat"`
	AuthorSignature string `json:"author_signature"`
}

// StandIn checks AGENTS_DECK_TELEGRAM_API, a stand-in for the Bot API in
// tests: it is used only when it is an http:// or https:// URL on this
// computer (localhost, 127.0.0.0/8 or ::1), so it can never point the
// bridges at a real Bot API host. ok is false for anything else, which is
// then ignored ("" with ok true: not set).
func StandIn(v string) (base string, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", true
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return "", false
	}
	host := u.Hostname()
	if host == "localhost" {
		return strings.TrimRight(v, "/"), true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return strings.TrimRight(v, "/"), true
	}
	return "", false
}
