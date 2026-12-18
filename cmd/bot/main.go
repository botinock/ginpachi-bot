package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/botinock/ginpachi-bot/internal/bot"
	"github.com/botinock/ginpachi-bot/internal/firestore"
	"github.com/botinock/ginpachi-bot/internal/gcpauth"
	"github.com/botinock/ginpachi-bot/internal/images"
	"github.com/botinock/ginpachi-bot/internal/llm"
	"github.com/botinock/ginpachi-bot/internal/telegram"
)

func main() {
	botToken := mustEnv("BOT_TOKEN")
	adminID := envInt64("ADMIN_ID")
	host := envDefault("HOST", "0.0.0.0")
	port := envDefault("PORT", "8080")
	webhookPath := envDefault("WEBHOOK_PATH", "/webhook")
	baseURL := os.Getenv("BASE_URL")
	webhookSecret := os.Getenv("WEBHOOK_SECRET_TOKEN")
	setWebhookOnStartup := envBool("SET_WEBHOOK_ON_STARTUP")
	notifyAdminLifecycle := envBool("NOTIFY_ADMIN_ON_LIFECYCLE")

	firestoreProject := firstNonEmpty(os.Getenv("FIRESTORE_PROJECT_ID"), os.Getenv("GOOGLE_CLOUD_PROJECT"))
	if firestoreProject == "" {
		log.Fatal("FIRESTORE_PROJECT_ID or GOOGLE_CLOUD_PROJECT must be set")
	}
	firestoreDB := envDefault("FIRESTORE_DATABASE_ID", "(default)")
	usersCollection := mustEnv("USERS_COLLECTION")
	chatsCollection := mustEnv("CHATS_COLLECTION")

	sharedHTTP := &http.Client{Timeout: 30 * time.Second}
	tokenProvider := gcpauth.NewTokenProvider(sharedHTTP)

	tgClient := telegram.NewClient(botToken, &http.Client{Timeout: 15 * time.Second})
	fsClient := firestore.NewClient(firestoreProject, firestoreDB, tokenProvider, sharedHTTP)
	userRepo := firestore.NewUserRepository(fsClient, usersCollection)
	chatRepo := firestore.NewChatRepository(fsClient, chatsCollection)
	llmClient := llm.NewClient(llm.Config{
		UseVertexAI: envBool("GOOGLE_GENAI_USE_VERTEXAI"),
		ProjectID:   firstNonEmpty(os.Getenv("GOOGLE_CLOUD_PROJECT"), firestoreProject),
		Location:    envDefault("GOOGLE_CLOUD_LOCATION", "global"),
		APIKey:      firstNonEmpty(os.Getenv("GEMINI_API_KEY"), os.Getenv("GOOGLE_API_KEY")),
		Model:       envDefault("GEMINI_MODEL", llm.ModelName),
	}, tokenProvider, sharedHTTP)
	imgProvider := images.NewProvider(os.Getenv("IMAGE_API_KEY"), os.Getenv("IMAGE_CX"), &http.Client{Timeout: 10 * time.Second})

	svc := bot.NewService(
		bot.Config{
			AdminID:            adminID,
			BaseURL:            baseURL,
			WebhookPath:        webhookPath,
			WebhookSecretToken: webhookSecret,
		},
		tgClient,
		userRepo,
		chatRepo,
		llmClient,
		imgProvider,
		bot.NewAntiFloodLimiter(5*time.Second),
	)

	if setWebhookOnStartup {
		startupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmdsOK, err1 := svc.SetCommands(startupCtx)
		whOK, err2 := svc.ConfigureWebhook(startupCtx)
		cancel()
		log.Printf("Startup registration: commands=%t (err=%v), webhook=%t (err=%v)", cmdsOK, err1, whOK, err2)
	}
	if notifyAdminLifecycle && adminID != 0 {
		notifyCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = tgClient.SendMessage(notifyCtx, adminID, "Bot started!", 0)
		cancel()
	}

	mux := buildMux(webhookPath, webhookSecret, svc)
	srv := &http.Server{
		Addr:              host + ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if notifyAdminLifecycle && adminID != 0 {
			_, _ = tgClient.SendMessage(shutdownCtx, adminID, "Bot stopped!", 0)
		}
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Printf("Listening on http://%s", srv.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("Server failed: %v", err)
	}
}

type updateHandler interface {
	HandleUpdate(ctx context.Context, upd telegram.Update) bool
}

func buildMux(webhookPath, webhookSecret string, handler updateHandler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("POST "+webhookPath, func(w http.ResponseWriter, r *http.Request) {
		if webhookSecret != "" {
			got := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
			if subtle.ConstantTimeCompare([]byte(got), []byte(webhookSecret)) != 1 {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
		}

		var upd telegram.Update
		if err := json.NewDecoder(r.Body).Decode(&upd); err != nil {
			http.Error(w, "Invalid JSON", http.StatusBadRequest)
			return
		}

		start := time.Now()
		handled := handler.HandleUpdate(r.Context(), upd)
		status := "not handled"
		if handled {
			status = "handled"
		}
		log.Printf("Update id=%d is %s. Duration %d ms", upd.UpdateID, status, time.Since(start).Milliseconds())

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	return mux
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("%s environment variable is not set", key)
	}
	return v
}

func envDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string) bool {
	switch strings.ToLower(os.Getenv(key)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func envInt64(key string) int64 {
	v := os.Getenv(key)
	if v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
