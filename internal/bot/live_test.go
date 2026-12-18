//go:build live

package bot

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/botinock/ginpachi-bot/internal/firestore"
	"github.com/botinock/ginpachi-bot/internal/gcpauth"
	"github.com/botinock/ginpachi-bot/internal/images"
	"github.com/botinock/ginpachi-bot/internal/llm"
)

func TestLiveIntegrations(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hc := &http.Client{Timeout: 25 * time.Second}
	tokens := gcpauth.NewTokenProvider(hc)

	// 1. Live Firestore CRUD + atomic increment
	fsClient := firestore.NewClient(
		os.Getenv("FIRESTORE_PROJECT_ID"),
		os.Getenv("FIRESTORE_DATABASE_ID"),
		tokens,
		hc,
	)
	userRepo := firestore.NewUserRepository(fsClient, os.Getenv("USERS_COLLECTION"))
	chatRepo := firestore.NewChatRepository(fsClient, os.Getenv("CHATS_COLLECTION"))

	topUsers, err := userRepo.ListTopUsersByRequests(ctx, 2)
	if err != nil {
		t.Fatalf("ListTopUsersByRequests failed: %v", err)
	}
	topChats, err := chatRepo.ListTopChatsByMessages(ctx, 2)
	if err != nil {
		t.Fatalf("ListTopChatsByMessages failed: %v", err)
	}
	t.Logf("FIRESTORE READ OK: topUsers=%d topChats=%d", len(topUsers), len(topChats))

	const testID int64 = 999999999998
	now := time.Now().UTC()
	if err := userRepo.CreateUser(ctx, firestore.User{
		UserID: testID, Username: "__go_smoke__", Role: firestore.RoleUser, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}
	defer func() { _ = userRepo.DeleteUser(ctx, testID) }()

	if err := userRepo.IncrementRequestCount(ctx, testID, 3); err != nil {
		t.Fatalf("IncrementRequestCount failed: %v", err)
	}
	got, err := userRepo.GetUser(ctx, testID)
	if err != nil || got == nil || got.RequestCount != 3 || got.TotalRequestsLifetime != 3 {
		t.Fatalf("GetUser after increment: got=%+v err=%v", got, err)
	}
	if err := userRepo.DeleteUser(ctx, testID); err != nil {
		t.Fatalf("DeleteUser failed: %v", err)
	}
	t.Logf("FIRESTORE CRUD + ATOMIC INCREMENT OK!")

	// 2. Live Vertex AI REST call
	llmClient := llm.NewClient(llm.Config{
		UseVertexAI: true,
		ProjectID:   os.Getenv("GOOGLE_CLOUD_PROJECT"),
		Location:    os.Getenv("GOOGLE_CLOUD_LOCATION"),
	}, tokens, hc)

	t0 := time.Now()
	res, err := llmClient.Explain(ctx, "猫")
	if err != nil {
		t.Fatalf("Vertex AI Explain failed: %v", err)
	}
	t.Logf("VERTEX AI OK in %dms | should_search_image=%v | answer=%q", time.Since(t0).Milliseconds(), res.ShouldSearchImage, res.Answer)

	// 3. Live Image lookup + download
	imgProvider := images.NewProvider(os.Getenv("IMAGE_API_KEY"), os.Getenv("IMAGE_CX"), hc)
	imgURL := imgProvider.Lookup(ctx, "寿司")
	if imgURL == "" {
		t.Fatal("Image lookup returned empty URL")
	}
	photoBytes, ct, ok := imgProvider.Download(ctx, imgURL)
	if !ok || len(photoBytes) < 1000 {
		t.Fatalf("Image download failed: ok=%v bytes=%d ct=%s", ok, len(photoBytes), ct)
	}
	t.Logf("IMAGE LOOKUP+DOWNLOAD OK: %d bytes (%s)", len(photoBytes), ct)
}
