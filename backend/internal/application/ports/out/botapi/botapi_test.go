package botapi

import (
	"encoding/json"
	"testing"
)

// A getUpdates answer as the Bot API sends it (made-up accounts and ids):
// the names the bridge reads are the Bot API's own.
const updatesFixture = `[
  {"update_id": 900001, "message": {"message_id": 11, "date": 1765000000,
    "from": {"id": 4242, "is_bot": false, "first_name": "Robin", "last_name": "Vale", "username": "robin_example", "language_code": "en"},
    "chat": {"id": 4242, "type": "private", "first_name": "Robin"},
    "text": "/start 8DHV-9PBT", "entities": [{"type": "bot_command", "offset": 0, "length": 6}]}},
  {"update_id": 900002, "message": {"message_id": 12, "date": 1765000060,
    "from": {"id": 4242, "is_bot": false, "first_name": "Robin"},
    "chat": {"id": -1007, "type": "supergroup", "title": "night crew"},
    "caption": "the log", "media_group_id": "mg-1",
    "photo": [{"file_id": "ph-s", "file_unique_id": "u1", "width": 90, "height": 60, "file_size": 1200},
              {"file_id": "ph-l", "file_unique_id": "u2", "width": 1280, "height": 853, "file_size": 98000}],
    "document": {"file_id": "doc-1", "file_unique_id": "u3", "file_name": "payments-1105.log", "mime_type": "text/plain", "file_size": 2048},
    "video": {"file_id": "vid-1", "file_size": 10}, "voice": {"file_id": "voi-1"}, "audio": {"file_id": "aud-1"},
    "video_note": {"file_id": "vn-1"}, "animation": {"file_id": "ani-1"},
    "sticker": {"file_id": "st-1", "file_size": 300, "is_animated": true, "is_video": false, "emoji": "👍",
                "thumbnail": {"file_id": "st-th", "width": 64, "height": 64}},
    "forward_origin": {"type": "user", "date": 1764990000,
      "sender_user": {"id": 5151, "is_bot": false, "first_name": "Sam"}, "sender_user_name": "Sam E",
      "sender_chat": {"id": -2002, "type": "channel", "title": "news"}, "chat": {"id": -2003, "type": "channel", "title": "more news"},
      "author_signature": "Sam"},
    "forward_from": {"id": 5151, "first_name": "Sam"}, "forward_sender_name": "Sam E",
    "forward_from_chat": {"id": -2002, "type": "channel", "title": "news"}, "forward_date": 1764990000}},
  {"update_id": 900003, "message": {"message_id": 13, "date": 1765000120, "chat": {"id": -1006, "type": "group", "title": "old"},
    "from": {"id": 4242, "first_name": "Robin"}, "migrate_to_chat_id": -1007}},
  {"update_id": 900004, "message": {"message_id": 1, "date": 1765000120, "chat": {"id": -1007, "type": "supergroup", "title": "old"},
    "from": {"id": 4242, "first_name": "Robin"}, "migrate_from_chat_id": -1006}},
  {"update_id": 900005, "my_chat_member": {"chat": {"id": -1007, "type": "supergroup", "title": "night crew"},
    "from": {"id": 4242, "is_bot": false, "first_name": "Robin"}, "date": 1765000200,
    "old_chat_member": {"status": "member", "user": {"id": 7, "is_bot": true, "first_name": "Deck"}},
    "new_chat_member": {"status": "administrator", "user": {"id": 7, "is_bot": true, "first_name": "Deck"}}}}
]`

func TestUpdatesKeepTheBotAPIsNames(t *testing.T) {
	var ups []Update
	if err := json.Unmarshal([]byte(updatesFixture), &ups); err != nil {
		t.Fatal(err)
	}
	if len(ups) != 5 || ups[0].ID != 900001 || ups[4].ID != 900005 {
		t.Fatalf("%d updates", len(ups))
	}
	m := ups[0].Message
	if m.ID != 11 || m.Date != 1765000000 || m.From.ID != 4242 || m.From.IsBot || m.From.Name() != "Robin Vale" ||
		m.From.Username != "robin_example" || m.Chat.ID != 4242 || m.Chat.Type != "private" || m.Text != "/start 8DHV-9PBT" {
		t.Errorf("text message: %+v from %+v", m, m.From)
	}
	m = ups[1].Message
	switch {
	case m.Chat.Title != "night crew" || m.Chat.Type != "supergroup" || m.Caption != "the log" || m.MediaGroupID != "mg-1":
		t.Errorf("group message: %+v", m)
	case len(m.Photo) != 2 || m.Photo[1].FileID != "ph-l" || m.Photo[1].Width != 1280 || m.Photo[1].Height != 853 || m.Photo[1].FileSize != 98000:
		t.Errorf("photo: %+v", m.Photo)
	case m.Document.FileID != "doc-1" || m.Document.FileName != "payments-1105.log" || m.Document.MimeType != "text/plain" || m.Document.FileSize != 2048:
		t.Errorf("document: %+v", m.Document)
	case m.Video.FileID != "vid-1" || m.Video.FileSize != 10 || m.Voice.FileID != "voi-1" || m.Audio.FileID != "aud-1" ||
		m.VideoNote.FileID != "vn-1" || m.Animation.FileID != "ani-1":
		t.Errorf("media: %+v %+v %+v %+v %+v", m.Video, m.Voice, m.Audio, m.VideoNote, m.Animation)
	case m.Sticker.FileID != "st-1" || m.Sticker.FileSize != 300 || !m.Sticker.IsAnimated || m.Sticker.IsVideo || m.Sticker.Emoji != "👍" ||
		m.Sticker.Thumbnail.FileID != "st-th":
		t.Errorf("sticker: %+v", m.Sticker)
	}
	o := m.Origin
	if o.Type != "user" || o.Date != 1764990000 || o.SenderUser.ID != 5151 || o.SenderUserName != "Sam E" || o.SenderChat.Title != "news" ||
		o.Chat.Title != "more news" || o.AuthorSignature != "Sam" {
		t.Errorf("forward origin: %+v", o)
	}
	if m.ForwardFrom.ID != 5151 || m.ForwardSenderName != "Sam E" || m.ForwardFromChat.Title != "news" || m.ForwardDate != 1764990000 {
		t.Errorf("old forward fields: %+v %q %+v %d", m.ForwardFrom, m.ForwardSenderName, m.ForwardFromChat, m.ForwardDate)
	}
	if ups[2].Message.MigrateToChatID != -1007 || ups[3].Message.MigrateFromChatID != -1006 {
		t.Errorf("migration: %d %d", ups[2].Message.MigrateToChatID, ups[3].Message.MigrateFromChatID)
	}
	u := ups[4].MyChatMember
	if ups[4].Message != nil || u.Chat.ID != -1007 || u.From.ID != 4242 || u.New.Status != "administrator" {
		t.Errorf("my_chat_member: %+v", u)
	}
}

// A message is kept in batch.json as the bridge read it: these exact names,
// so an inbox written by an older deck reads the same.
func TestMessageAsKept(t *testing.T) {
	m := Message{ID: 12, From: &User{ID: 4242, FirstName: "Robin"}, Chat: Chat{ID: -1007, Type: "supergroup", Title: "night crew"},
		Date: 1765000060, Text: "hi", Photo: []PhotoSize{{FileID: "ph", Width: 1, Height: 2, FileSize: 3}},
		Document: &Document{FileID: "d", FileName: "a.log"}, Sticker: &Sticker{FileID: "s", IsVideo: true},
		Origin: &Origin{Type: "hidden_user", Date: 1, SenderUserName: "Sam"}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"message_id":12,"from":{"id":4242,"is_bot":false,"first_name":"Robin","last_name":"","username":""},` +
		`"chat":{"id":-1007,"type":"supergroup","title":"night crew"},"date":1765000060,"text":"hi","caption":"","media_group_id":"",` +
		`"photo":[{"file_id":"ph","width":1,"height":2,"file_size":3}],"document":{"file_id":"d","file_name":"a.log"},` +
		`"video":null,"voice":null,"audio":null,"video_note":null,"animation":null,"sticker":{"file_id":"s","is_video":true},` +
		`"forward_origin":{"type":"hidden_user","date":1,"sender_user":null,"sender_user_name":"Sam","sender_chat":null,"chat":null,"author_signature":""},` +
		`"forward_from":null,"forward_sender_name":"","forward_from_chat":null,"forward_date":0,"migrate_to_chat_id":0,"migrate_from_chat_id":0}`
	if string(b) != want {
		t.Errorf("got\n%s\nwant\n%s", b, want)
	}
}
