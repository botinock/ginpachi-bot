package bot

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/botinock/ginpachi-bot/internal/firestore"
	"github.com/botinock/ginpachi-bot/internal/llm"
	"github.com/botinock/ginpachi-bot/internal/telegram"
)

type sentMessage struct {
	chatID  int64
	text    string
	replyTo int64
}

type editedPhoto struct {
	chatID    int64
	msgID     int64
	photo     []byte
	mediaType string
	caption   string
}

type fakeTG struct {
	mu      sync.Mutex
	sent    []sentMessage
	drafts  []string
	actions []string
	edited  []editedPhoto
	setupOK bool
}

func (f *fakeTG) SendChatAction(_ context.Context, _ int64, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, action)
	return nil
}

func (f *fakeTG) SendMessageDraft(_ context.Context, _, _ int64, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drafts = append(f.drafts, text)
	return nil
}

func (f *fakeTG) SendMessage(_ context.Context, chatID int64, text string, replyTo int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentMessage{chatID: chatID, text: text, replyTo: replyTo})
	return int64(100 + len(f.sent)), nil
}

func (f *fakeTG) EditMessageMediaPhoto(_ context.Context, chatID, msgID int64, photo []byte, ct, caption string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edited = append(f.edited, editedPhoto{chatID: chatID, msgID: msgID, photo: photo, mediaType: ct, caption: caption})
	return nil
}

func (f *fakeTG) SetMyCommands(context.Context, []telegram.BotCommand) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setupOK = true
	return true, nil
}

func (f *fakeTG) SetWebhook(context.Context, string, string, []string) (bool, error) {
	return true, nil
}

type fakeUsers struct {
	mu         sync.Mutex
	users      map[int64]firestore.User
	increments int64
}

func (f *fakeUsers) GetUser(_ context.Context, id int64) (*firestore.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[id]; ok {
		return &u, nil
	}
	return nil, nil
}

func (f *fakeUsers) CreateUser(_ context.Context, u firestore.User) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[u.UserID] = u
	return nil
}

func (f *fakeUsers) UpdateUser(_ context.Context, u firestore.User) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[u.UserID] = u
	return nil
}

func (f *fakeUsers) IncrementRequestCount(_ context.Context, _ int64, delta int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.increments += delta
	return nil
}

func (f *fakeUsers) ResetDailyLimit(context.Context, int64) error             { return nil }
func (f *fakeUsers) SetRole(context.Context, int64, firestore.UserRole) error { return nil }
func (f *fakeUsers) ListTopUsersByRequests(context.Context, int) ([]firestore.User, error) {
	return nil, nil
}
func (f *fakeUsers) ListTopUsersByDailyRequests(context.Context, int) ([]firestore.User, error) {
	return nil, nil
}

type fakeChats struct{}

func (fakeChats) GetChat(context.Context, int64) (*firestore.Chat, error)   { return nil, nil }
func (fakeChats) CreateChat(context.Context, firestore.Chat) error          { return nil }
func (fakeChats) UpdateChat(context.Context, firestore.Chat) error          { return nil }
func (fakeChats) IncrementMessageCount(context.Context, int64, int64) error { return nil }
func (fakeChats) ListChats(context.Context, int) ([]firestore.Chat, error)  { return nil, nil }
func (fakeChats) ListTopChatsByMessages(context.Context, int) ([]firestore.Chat, error) {
	return nil, nil
}

type fakeLLM struct {
	chunks []string
	res    llm.WordResponse
	err    error
}

func (f fakeLLM) ExplainStream(_ context.Context, _ string, onPartial func(string)) (llm.WordResponse, error) {
	if onPartial != nil {
		for _, ch := range f.chunks {
			onPartial(ch)
		}
	}
	return f.res, f.err
}

type fakeImages struct {
	gotQuery string
	bytes    []byte
	ct       string
}

func (f *fakeImages) FetchImage(_ context.Context, query string) ([]byte, string, bool) {
	f.gotQuery = query
	if len(f.bytes) == 0 {
		return nil, "", false
	}
	return f.bytes, f.ct, true
}

func makeUpdate(userID int64, text string) telegram.Update {
	return telegram.Update{
		UpdateID: 1,
		Message: &telegram.Message{
			MessageID: 10,
			DateUnix:  time.Now().Unix(),
			Chat:      telegram.Chat{ID: userID, Type: "private"},
			From:      &telegram.User{ID: userID, Username: "tester"},
			Text:      text,
		},
	}
}

func TestExplain402RepliesAndNotifiesAdmin(t *testing.T) {
	tg := &fakeTG{}
	now := time.Now().UTC()
	users := &fakeUsers{users: map[int64]firestore.User{
		42: {UserID: 42, Username: "tester", Role: firestore.RoleUser, CreatedAt: now, UpdatedAt: now},
	}}
	svc := NewService(
		Config{AdminID: 999},
		tg, users, fakeChats{},
		fakeLLM{err: &llm.APIError{Code: 402, Message: "depleted"}},
		&fakeImages{},
		NewAntiFloodLimiter(0),
	)

	if !svc.HandleUpdate(context.Background(), makeUpdate(42, "/word 猫")) {
		t.Fatal("expected handled=true")
	}
	if len(tg.sent) != 2 {
		t.Fatalf("expected 2 messages (user + admin), got %d: %+v", len(tg.sent), tg.sent)
	}
	if tg.sent[0].chatID != 42 || !strings.Contains(tg.sent[0].text, "тимчасово недоступний") {
		t.Errorf("unexpected user reply: %+v", tg.sent[0])
	}
	if tg.sent[1].chatID != 999 || !strings.Contains(tg.sent[1].text, "402") {
		t.Errorf("unexpected admin alert: %+v", tg.sent[1])
	}
}

func TestExplainStreamsDraftEscapesHTMLAndUploadsImage(t *testing.T) {
	tg := &fakeTG{}
	now := time.Now().UTC()
	users := &fakeUsers{users: map[int64]firestore.User{
		42: {UserID: 42, Username: "tester", Role: firestore.RoleUser, CreatedAt: now, UpdatedAt: now},
	}}
	imgs := &fakeImages{bytes: []byte("JPG"), ct: "image/jpeg"}
	svc := NewService(
		Config{AdminID: 999},
		tg, users, fakeChats{},
		fakeLLM{
			chunks: []string{"A < B"},
			res:    llm.WordResponse{Answer: "A < B & C", ImageQuery: "猫 動物 写真"},
		},
		imgs,
		NewAntiFloodLimiter(0),
	)

	svc.HandleUpdate(context.Background(), makeUpdate(42, "/word 猫"))

	if len(tg.drafts) != 1 || tg.drafts[0] != "A < B" {
		t.Fatalf("expected 1 streamed draft in private chat, got %+v", tg.drafts)
	}
	if len(tg.sent) != 1 || tg.sent[0].text != "A &lt; B &amp; C" {
		t.Fatalf("expected escaped HTML reply, got %+v", tg.sent)
	}
	if imgs.gotQuery != "猫 動物 写真" {
		t.Fatalf("expected LLM image query '猫 動物 写真', got %q", imgs.gotQuery)
	}
	if len(tg.edited) != 1 || string(tg.edited[0].photo) != "JPG" || tg.edited[0].caption != "A &lt; B &amp; C" {
		t.Fatalf("expected photo edit, got %+v", tg.edited)
	}
	if users.increments != 1 {
		t.Fatalf("expected 1 increment, got %d", users.increments)
	}
}

func TestGroupChatUsesTypingNotDraft(t *testing.T) {
	tg := &fakeTG{}
	now := time.Now().UTC()
	users := &fakeUsers{users: map[int64]firestore.User{
		42: {UserID: 42, Username: "tester", Role: firestore.RoleUser, CreatedAt: now, UpdatedAt: now},
	}}
	svc := NewService(
		Config{AdminID: 999},
		tg, users, fakeChats{},
		fakeLLM{
			chunks: []string{"partial"},
			res:    llm.WordResponse{Answer: "final"},
		},
		&fakeImages{},
		NewAntiFloodLimiter(0),
	)

	upd := makeUpdate(42, "/word 猫")
	upd.Message.Chat = telegram.Chat{ID: -1001, Type: "supergroup", Title: "JP"}
	svc.HandleUpdate(context.Background(), upd)

	if len(tg.drafts) != 0 {
		t.Fatalf("expected no drafts in group chat, got %+v", tg.drafts)
	}
	if len(tg.actions) != 1 || tg.actions[0] != "typing" {
		t.Fatalf("expected typing action in group chat, got %+v", tg.actions)
	}
}

func TestNonAdminBlockedOnSetup(t *testing.T) {
	tg := &fakeTG{}
	svc := NewService(
		Config{AdminID: 999},
		tg, &fakeUsers{users: map[int64]firestore.User{}}, fakeChats{},
		fakeLLM{}, &fakeImages{}, NewAntiFloodLimiter(0),
	)

	if svc.HandleUpdate(context.Background(), makeUpdate(42, "/setup")) {
		t.Fatal("expected non-admin /setup to return false")
	}
	if tg.setupOK {
		t.Fatal("SetMyCommands should not be called for non-admin")
	}
}

func TestExtractTargetTextPriority(t *testing.T) {
	msg := &telegram.Message{
		Quote:          &telegram.TextQuote{Text: " 犬 "},
		ReplyToMessage: &telegram.Message{Text: " 桜 "},
	}
	if got := extractTargetText(msg, " 猫 "); got != "猫" {
		t.Errorf("got %q, want 猫", got)
	}
	if got := extractTargetText(msg, ""); got != "犬" {
		t.Errorf("got %q, want 犬", got)
	}
	msg.Quote = nil
	if got := extractTargetText(msg, ""); got != "桜" {
		t.Errorf("got %q, want 桜", got)
	}
}
