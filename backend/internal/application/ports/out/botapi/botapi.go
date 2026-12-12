// Package botapi is the port for the Telegram Bot API: what the Telegram
// bridge asks of it, and the parts of its answers the bridge reads. The real
// adapter is telegram.API (HTTPS, long polling); memory.BotAPI is a scripted
// one for tests.
//
// The types keep the Bot API's own JSON names: a batch of messages is saved
// as they came (batch.json), so they are also the inbox's file format.
package botapi

import (
	"context"
	"errors"
	"strings"
	"time"
)

// BotAPI is one bot's side of the Bot API.
type BotAPI interface {
	// GetMe returns the bot itself: it checks the token.
	GetMe(ctx context.Context) (User, error)
	// GetUpdates waits up to timeout for updates from offset on. Asking
	// with an offset tells Telegram every update before it was read.
	GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error)
	// SendMessage sends text to a chat and returns the new message's id.
	SendMessage(ctx context.Context, chat int64, text string) (int64, error)
	// EditMessageText changes the text of a message the bot sent.
	EditMessageText(ctx context.Context, chat, msg int64, text string) error
	// Typing shows "typing…" in a chat for a few seconds.
	Typing(ctx context.Context, chat int64) error
	// ChatMember is an account's status in a chat (creator, administrator,
	// member, restricted, left, kicked).
	ChatMember(ctx context.Context, chat, user int64) (string, error)
	// MemberCount is how many accounts are in a chat, the bot included.
	MemberCount(ctx context.Context, chat int64) (int, error)
	// LeaveChat takes the bot out of a chat.
	LeaveChat(ctx context.Context, chat int64) error
	// Download saves a file to dst and returns the file's path on
	// Telegram's side (its extension names the kind). ErrTooBig for a file
	// over MaxDownload.
	Download(ctx context.Context, fileID, dst string) (string, error)
}

// MaxDownload is the biggest file the Bot API lets a bot download.
const MaxDownload = 20 << 20

// ErrUnauthorized: the Bot API refused the token (revoked or mistyped).
var ErrUnauthorized = errors.New("the bot token was refused: make a new one with @BotFather and run agentctl telegram setup")

// ErrTooBig: the Bot API doesn't hand a bot files over MaxDownload.
var ErrTooBig = errors.New("too big for the Bot API")

// ErrConflict: another program polls this bot, or it has a webhook.
var ErrConflict = errors.New("another program is reading this bot's messages (or it has a webhook): stop it, or make a separate bot")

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
