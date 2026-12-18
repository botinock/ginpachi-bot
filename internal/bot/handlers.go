package bot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/botinock/ginpachi-bot/internal/firestore"
	"github.com/botinock/ginpachi-bot/internal/llm"
	"github.com/botinock/ginpachi-bot/internal/telegram"
)

const (
	telegramCaptionLimit = 1024
	draftThrottle        = 250 * time.Millisecond
)

type TelegramAPI interface {
	SendChatAction(ctx context.Context, chatID int64, action string) error
	SendMessageDraft(ctx context.Context, chatID, draftID int64, text string) error
	SendMessage(ctx context.Context, chatID int64, text string, replyToMessageID int64) (int64, error)
	EditMessageMediaPhoto(ctx context.Context, chatID, messageID int64, photoBytes []byte, contentType, caption string) error
	SetMyCommands(ctx context.Context, commands []telegram.BotCommand) (bool, error)
	SetWebhook(ctx context.Context, webhookURL, secretToken string, allowedUpdates []string) (bool, error)
}

type UserStore interface {
	GetUser(ctx context.Context, userID int64) (*firestore.User, error)
	CreateUser(ctx context.Context, u firestore.User) error
	UpdateUser(ctx context.Context, u firestore.User) error
	IncrementRequestCount(ctx context.Context, userID, delta int64) error
	ResetDailyLimit(ctx context.Context, userID int64) error
	SetRole(ctx context.Context, userID int64, role firestore.UserRole) error
	ListTopUsersByRequests(ctx context.Context, limit int) ([]firestore.User, error)
	ListTopUsersByDailyRequests(ctx context.Context, limit int) ([]firestore.User, error)
}

type ChatStore interface {
	GetChat(ctx context.Context, chatID int64) (*firestore.Chat, error)
	CreateChat(ctx context.Context, c firestore.Chat) error
	UpdateChat(ctx context.Context, c firestore.Chat) error
	IncrementMessageCount(ctx context.Context, chatID, delta int64) error
	ListChats(ctx context.Context, limit int) ([]firestore.Chat, error)
	ListTopChatsByMessages(ctx context.Context, limit int) ([]firestore.Chat, error)
}

type Explainer interface {
	ExplainStream(ctx context.Context, word string, onPartial func(text string)) (llm.WordResponse, error)
}

type ImageFetcher interface {
	FetchImage(ctx context.Context, query string) ([]byte, string, bool)
}

type Config struct {
	AdminID            int64
	BaseURL            string
	WebhookPath        string
	WebhookSecretToken string
}

type Service struct {
	cfg       Config
	tg        TelegramAPI
	users     UserStore
	chats     ChatStore
	llm       Explainer
	images    ImageFetcher
	antiFlood *AntiFloodLimiter
}

func NewService(
	cfg Config,
	tg TelegramAPI,
	users UserStore,
	chats ChatStore,
	explainer Explainer,
	img ImageFetcher,
	limiter *AntiFloodLimiter,
) *Service {
	if limiter == nil {
		limiter = NewAntiFloodLimiter(5 * time.Second)
	}
	return &Service{
		cfg:       cfg,
		tg:        tg,
		users:     users,
		chats:     chats,
		llm:       explainer,
		images:    img,
		antiFlood: limiter,
	}
}

func (s *Service) HandleUpdate(ctx context.Context, upd telegram.Update) bool {
	if upd.Message == nil {
		return false
	}
	msg := upd.Message
	cmd, args, ok := telegram.ParseCommand(msg.Text)
	if !ok {
		return false
	}

	isAdminCmd := false
	switch cmd {
	case "start", "help", "word", "ex", "profile":
	case "setup", "top_users", "top_users_today", "top_chats", "set_role", "send_mail":
		isAdminCmd = true
	default:
		return false
	}

	if msg.From != nil && s.antiFlood.IsLimited(msg.From.ID) {
		_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Зачекай", 0)
		return true
	}

	if isAdminCmd {
		if !s.isAdmin(msg) {
			return false
		}
		switch cmd {
		case "setup":
			s.handleSetup(ctx, msg)
		case "top_users":
			s.handleTopUsers(ctx, msg)
		case "top_users_today":
			s.handleTopUsersToday(ctx, msg)
		case "top_chats":
			s.handleTopChats(ctx, msg)
		case "set_role":
			s.handleSetRole(ctx, msg, args)
		case "send_mail":
			s.handleSendMail(ctx, msg, args)
		}
		return true
	}

	switch cmd {
	case "start":
		s.handleStart(ctx, msg)
	case "help":
		s.handleHelp(ctx, msg)
	case "word", "ex":
		s.handleExplain(ctx, msg, args)
	case "profile":
		s.handleProfile(ctx, msg)
	}
	return true
}

func (s *Service) isAdmin(msg *telegram.Message) bool {
	return s.cfg.AdminID != 0 && msg.From != nil && msg.From.ID == s.cfg.AdminID
}

func (s *Service) notifyAdmin(ctx context.Context, text string) {
	if s.cfg.AdminID == 0 {
		return
	}
	if _, err := s.tg.SendMessage(ctx, s.cfg.AdminID, html.EscapeString(text), 0); err != nil {
		log.Printf("Failed to notify admin: %v", err)
	}
}

func (s *Service) SetCommands(ctx context.Context) (bool, error) {
	return s.tg.SetMyCommands(ctx, []telegram.BotCommand{
		{Command: "help", Description: "Викликати підказку"},
		{Command: "word", Description: "Пояснити японське слово українською"},
		{Command: "profile", Description: "Твій профіль"},
	})
}

func (s *Service) ConfigureWebhook(ctx context.Context) (bool, error) {
	if s.cfg.BaseURL == "" || s.cfg.WebhookPath == "" {
		log.Printf("BASE_URL or WEBHOOK_PATH not set; skipping webhook registration")
		return false, nil
	}
	return s.tg.SetWebhook(ctx, s.cfg.BaseURL+s.cfg.WebhookPath, s.cfg.WebhookSecretToken, []string{"message"})
}

func (s *Service) updateUser(ctx context.Context, msg *telegram.Message) *firestore.User {
	if msg.From == nil {
		return nil
	}
	user, err := s.users.GetUser(ctx, msg.From.ID)
	if err != nil {
		log.Printf("Failed to load user %d: %v", msg.From.ID, err)
		return nil
	}
	now := time.Now().UTC()
	if user == nil {
		created := firestore.User{
			UserID:    msg.From.ID,
			Username:  msg.From.Username,
			Role:      firestore.RoleUser,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := s.users.CreateUser(ctx, created); err != nil {
			log.Printf("Failed to create user %d: %v", created.UserID, err)
			return nil
		}
		user = &created
		s.notifyAdmin(ctx, fmt.Sprintf("Новий юзер! %d (@%s)", user.UserID, user.Username))
	}

	if user.Username != msg.From.Username {
		user.Username = msg.From.Username
		if err := s.users.UpdateUser(ctx, *user); err != nil {
			log.Printf("Failed to update user %d: %v", user.UserID, err)
		}
	}

	if sameDayBefore(user.UpdatedAt, msg.DateUTC()) {
		if err := s.users.ResetDailyLimit(ctx, user.UserID); err != nil {
			log.Printf("Failed to reset daily limit for %d: %v", user.UserID, err)
		} else {
			user.RequestCount = 0
		}
	}

	if user.Username == "" {
		_, _ = s.tg.SendMessage(
			ctx,
			msg.Chat.ID,
			"Для використання бота необхідно встановити юзернейм у налаштуваннях Telegram.",
			msg.MessageID,
		)
		return nil
	}
	if user.RequestCount >= user.DailyLimit() {
		_, _ = s.tg.SendMessage(
			ctx,
			msg.Chat.ID,
			"Твій денний ліміт запитів вичерпано. Спробуй завтра або онови свій план.",
			msg.MessageID,
		)
		return nil
	}
	return user
}

func (s *Service) updateChat(ctx context.Context, msg *telegram.Message) {
	if msg.Chat.Type == "private" {
		return
	}
	chat, err := s.chats.GetChat(ctx, msg.Chat.ID)
	if err != nil {
		log.Printf("Failed to load chat %d: %v", msg.Chat.ID, err)
		return
	}
	now := time.Now().UTC()
	if chat == nil {
		created := firestore.Chat{
			ChatID:       msg.Chat.ID,
			ChatName:     msg.Chat.Title,
			ChatUsername: msg.Chat.Username,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if err := s.chats.CreateChat(ctx, created); err != nil {
			log.Printf("Failed to create chat %d: %v", created.ChatID, err)
			return
		}
		chat = &created
		s.notifyAdmin(ctx, fmt.Sprintf("Новий чат! %s, %d", formatChatLabel(*chat), chat.ChatID))
	}

	if chat.ChatUsername != msg.Chat.Username || chat.ChatName != msg.Chat.Title {
		chat.ChatUsername = msg.Chat.Username
		chat.ChatName = msg.Chat.Title
		if err := s.chats.UpdateChat(ctx, *chat); err != nil {
			log.Printf("Failed to update chat %d: %v", chat.ChatID, err)
		}
	}

	if err := s.chats.IncrementMessageCount(ctx, msg.Chat.ID, 1); err != nil {
		log.Printf("Failed to increment chat %d messages: %v", msg.Chat.ID, err)
	}
}

func (s *Service) handleStart(ctx context.Context, msg *telegram.Message) {
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); _, _ = s.tg.SendMessage(ctx, msg.Chat.ID, startMessage(), 0) }()
	go func() { defer wg.Done(); s.updateUser(ctx, msg) }()
	go func() { defer wg.Done(); s.updateChat(ctx, msg) }()
	wg.Wait()
}

func (s *Service) handleHelp(ctx context.Context, msg *telegram.Message) {
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); _, _ = s.tg.SendMessage(ctx, msg.Chat.ID, helpMessage, 0) }()
	go func() { defer wg.Done(); s.updateUser(ctx, msg) }()
	go func() { defer wg.Done(); s.updateChat(ctx, msg) }()
	wg.Wait()
}

func (s *Service) handleExplain(ctx context.Context, msg *telegram.Message, args string) {
	var user *firestore.User
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); user = s.updateUser(ctx, msg) }()
	go func() { defer wg.Done(); s.updateChat(ctx, msg) }()
	if msg.Chat.Type != "private" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.tg.SendChatAction(ctx, msg.Chat.ID, "typing")
		}()
	}
	wg.Wait()

	if user == nil {
		return
	}

	word := extractTargetText(msg, args)
	if word == "" {
		_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Введи слово, яке треба пояснити.", msg.MessageID)
		return
	}

	var onPartial func(string)
	if msg.Chat.Type == "private" {
		var lastSent string
		var lastSentAt time.Time
		onPartial = func(text string) {
			if text == "" || text == lastSent {
				return
			}
			now := time.Now()
			if !lastSentAt.IsZero() && now.Sub(lastSentAt) < draftThrottle {
				return
			}
			if err := s.tg.SendMessageDraft(ctx, msg.Chat.ID, msg.MessageID, text); err == nil {
				lastSent = text
				lastSentAt = now
			}
		}
	}

	res, err := s.llm.ExplainStream(ctx, word, onPartial)
	if err != nil {
		var apiErr *llm.APIError
		if errors.As(err, &apiErr) {
			log.Printf("Gemini API error for word '%s': code=%d msg=%s", word, apiErr.Code, apiErr.Message)
			if apiErr.Code == 402 || apiErr.Code == 429 {
				_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Вибач, зараз сервіс тимчасово недоступний. Спробуй пізніше.", msg.MessageID)
				s.notifyAdmin(ctx, fmt.Sprintf("Gemini API error (%d): %s", apiErr.Code, apiErr.Message))
				return
			}
		} else {
			log.Printf("Unexpected error while explaining '%s': %v", word, err)
		}
		_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Не вдалося пояснити слово. Спробуй ще раз трохи пізніше.", msg.MessageID)
		return
	}

	safeAnswer := html.EscapeString(res.Answer)
	wantPhoto := res.ImageQuery != "" && utf8.RuneCountInString(safeAnswer) <= telegramCaptionLimit && s.images != nil

	var replyMsgID int64
	var sendErr error
	var photoBytes []byte
	var photoCT string
	var hasPhoto bool

	var postWG sync.WaitGroup
	postWG.Add(2)
	go func() {
		defer postWG.Done()
		replyMsgID, sendErr = s.tg.SendMessage(ctx, msg.Chat.ID, safeAnswer, msg.MessageID)
	}()
	go func() {
		defer postWG.Done()
		if err := s.users.IncrementRequestCount(ctx, user.UserID, 1); err != nil {
			log.Printf("Failed incrementing count for %d: %v", user.UserID, err)
		}
	}()
	if wantPhoto {
		postWG.Add(1)
		go func() {
			defer postWG.Done()
			photoBytes, photoCT, hasPhoto = s.images.FetchImage(ctx, res.ImageQuery)
		}()
	}
	postWG.Wait()

	if sendErr != nil {
		log.Printf("Failed sending reply for '%s': %v", word, sendErr)
		return
	}
	if hasPhoto && replyMsgID != 0 {
		if err := s.tg.EditMessageMediaPhoto(ctx, msg.Chat.ID, replyMsgID, photoBytes, photoCT, safeAnswer); err != nil {
			log.Printf("Failed attaching image for '%s' (query=%q): %v", word, res.ImageQuery, err)
		}
	}
}

func (s *Service) handleProfile(ctx context.Context, msg *telegram.Message) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); s.updateUser(ctx, msg) }()
	go func() { defer wg.Done(); s.updateChat(ctx, msg) }()
	wg.Wait()

	if msg.From == nil {
		return
	}
	user, err := s.users.GetUser(ctx, msg.From.ID)
	if err != nil || user == nil {
		_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "В тебе ще немає профілю.", 0)
		return
	}
	_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, html.EscapeString(formatUserProfile(*user)), 0)
}

func (s *Service) handleTopUsers(ctx context.Context, msg *telegram.Message) {
	users, err := s.users.ListTopUsersByRequests(ctx, 10)
	if err != nil {
		log.Printf("ListTopUsersByRequests error: %v", err)
		return
	}
	lines := []string{"Топ користувачів за загальною кількістю запитів:"}
	for i, u := range users {
		lines = append(lines, fmt.Sprintf("%d. %s: %d", i+1, formatUserLabel(u), u.TotalRequestsLifetime))
	}
	_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, html.EscapeString(strings.Join(lines, "\n")), 0)
}

func (s *Service) handleTopUsersToday(ctx context.Context, msg *telegram.Message) {
	users, err := s.users.ListTopUsersByDailyRequests(ctx, 10)
	if err != nil {
		log.Printf("ListTopUsersByDailyRequests error: %v", err)
		return
	}
	lines := []string{"Топ користувачів за кількістю запитів сьогодні:"}
	idx := 1
	msgDay := msg.DateUTC().Format("2006-01-02")
	for _, u := range users {
		if u.UpdatedAt.UTC().Format("2006-01-02") != msgDay {
			continue
		}
		lines = append(lines, fmt.Sprintf("%d. %s: %d", idx, formatUserLabel(u), u.RequestCount))
		idx++
	}
	_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, html.EscapeString(strings.Join(lines, "\n")), 0)
}

func (s *Service) handleTopChats(ctx context.Context, msg *telegram.Message) {
	chats, err := s.chats.ListTopChatsByMessages(ctx, 10)
	if err != nil {
		log.Printf("ListTopChatsByMessages error: %v", err)
		return
	}
	lines := []string{"Топ чатів за кількістю повідомлень:"}
	for i, c := range chats {
		lines = append(lines, fmt.Sprintf("%d. %s, %d: %d", i+1, formatChatLabel(c), c.ChatID, c.MessageCount))
	}
	_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, html.EscapeString(strings.Join(lines, "\n")), 0)
}

func (s *Service) handleSetRole(ctx context.Context, msg *telegram.Message, args string) {
	role, ok := firestore.ValidRole(strings.TrimSpace(args))
	if !ok {
		_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Невідома роль. Доступні ролі: user, premium_user, admin", msg.MessageID)
		return
	}
	if msg.ReplyToMessage == nil || msg.ReplyToMessage.From == nil {
		_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Щоб встановити роль, відповідай на повідомлення користувача.", msg.MessageID)
		return
	}
	if err := s.users.SetRole(ctx, msg.ReplyToMessage.From.ID, role); err != nil {
		log.Printf("SetRole error: %v", err)
		return
	}
	_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Зроблено.", 0)
}

func (s *Service) handleSendMail(ctx context.Context, msg *telegram.Message, args string) {
	if args == "" {
		_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Введи текст розсилки.", msg.MessageID)
		return
	}

	users, _ := s.users.ListTopUsersByRequests(ctx, 1000)
	var failedUsers []firestore.User
	for _, u := range users {
		if _, err := s.tg.SendMessage(ctx, u.UserID, args, 0); err != nil {
			failedUsers = append(failedUsers, u)
		}
	}

	chats, _ := s.chats.ListChats(ctx, 1000)
	var failedChats []firestore.Chat
	for _, c := range chats {
		if _, err := s.tg.SendMessage(ctx, c.ChatID, args, 0); err != nil {
			failedChats = append(failedChats, c)
		}
	}

	if len(failedUsers) > 0 {
		lines := []string{"Не вдалося надіслати повідомлення наступним користувачам:"}
		for _, u := range failedUsers {
			lines = append(lines, fmt.Sprintf("- @%s, %d", u.Username, u.UserID))
		}
		s.notifyAdmin(ctx, strings.Join(lines, "\n"))
	}
	if len(failedChats) > 0 {
		lines := []string{"Не вдалося надіслати повідомлення наступним чатам:"}
		for _, c := range failedChats {
			lines = append(lines, fmt.Sprintf("- %s, %d", formatChatLabel(c), c.ChatID))
		}
		s.notifyAdmin(ctx, strings.Join(lines, "\n"))
	}
	_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, "Розсилка завершена.", 0)
}

func (s *Service) handleSetup(ctx context.Context, msg *telegram.Message) {
	var cmdsOK, whOK bool
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		var err error
		cmdsOK, err = s.SetCommands(ctx)
		if err != nil {
			log.Printf("SetCommands error: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		var err error
		whOK, err = s.ConfigureWebhook(ctx)
		if err != nil {
			log.Printf("ConfigureWebhook error: %v", err)
		}
	}()
	wg.Wait()

	_, _ = s.tg.SendMessage(ctx, msg.Chat.ID, fmt.Sprintf("Setup complete: commands=%t, webhook=%t", cmdsOK, whOK), 0)
}

func extractTargetText(msg *telegram.Message, args string) string {
	if s := strings.TrimSpace(args); s != "" {
		return s
	}
	if msg.Quote != nil {
		if s := strings.TrimSpace(msg.Quote.Text); s != "" {
			return s
		}
	}
	if msg.ReplyToMessage != nil {
		if s := strings.TrimSpace(msg.ReplyToMessage.Text); s != "" {
			return s
		}
	}
	return ""
}

func formatUserLabel(u firestore.User) string {
	if u.Username != "" {
		return "@" + u.Username
	}
	return fmt.Sprintf("User ID: %d", u.UserID)
}

func formatChatLabel(c firestore.Chat) string {
	if c.ChatUsername != "" {
		return "@" + c.ChatUsername
	}
	if c.ChatName != "" {
		return c.ChatName
	}
	return fmt.Sprintf("%d", c.ChatID)
}

func formatUserProfile(u firestore.User) string {
	var sb strings.Builder
	if u.Username != "" {
		sb.WriteString("@" + u.Username + "\n")
	} else {
		sb.WriteString("Username: Не поставлено\n")
	}
	fmt.Fprintf(&sb, "Роль: %s\n", u.Role)
	fmt.Fprintf(&sb, "Запитів сьогодні: %d/%d\n", u.RequestCount, u.DailyLimit())
	fmt.Fprintf(&sb, "Запитів за весь час: %d\n", u.TotalRequestsLifetime)
	fmt.Fprintf(&sb, "Перший запит: %s\n", u.CreatedAt.UTC().Format("2006-01-02 15:04:05 UTC"))
	fmt.Fprintf(&sb, "Останній запит: %s\n", u.UpdatedAt.UTC().Format("2006-01-02 15:04:05 UTC"))
	return sb.String()
}

func sameDayBefore(updatedAt, messageDate time.Time) bool {
	u := updatedAt.UTC()
	m := messageDate.UTC()
	uy, um, ud := u.Date()
	my, mm, md := m.Date()
	return time.Date(uy, um, ud, 0, 0, 0, 0, time.UTC).Before(time.Date(my, mm, md, 0, 0, 0, 0, time.UTC))
}
