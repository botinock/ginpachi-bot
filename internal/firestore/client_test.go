package firestore

import (
	"reflect"
	"testing"
	"time"
)

func TestEncodeDecodeRoundtrip(t *testing.T) {
	now := time.Date(2026, 12, 18, 21, 45, 0, 123456000, time.UTC)
	original := map[string]any{
		"none_val":   nil,
		"bool_true":  true,
		"bool_false": false,
		"int_val":    int64(1234567890123),
		"float_val":  3.14,
		"str_val":    "猫",
		"dt_val":     now,
		"nested":     map[string]any{"a": int64(1), "b": []any{"x", int64(2)}},
	}

	encoded := EncodeFields(original)
	if !reflect.DeepEqual(encoded["bool_true"], map[string]any{"booleanValue": true}) {
		t.Fatalf("unexpected bool encoding: %#v", encoded["bool_true"])
	}
	if !reflect.DeepEqual(encoded["int_val"], map[string]any{"integerValue": "1234567890123"}) {
		t.Fatalf("unexpected int encoding: %#v", encoded["int_val"])
	}

	decoded := DecodeFields(encoded)
	if !reflect.DeepEqual(decoded, original) {
		t.Fatalf("roundtrip mismatch:\ngot:  %#v\nwant: %#v", decoded, original)
	}
}

func TestUserAndChatRoundtrip(t *testing.T) {
	now := time.Date(2026, 12, 18, 21, 45, 0, 0, time.UTC)
	user := User{
		UserID:                42,
		Username:              "kirirou",
		Role:                  RolePremiumUser,
		RequestCount:          7,
		TotalRequestsLifetime: 99,
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	restoredUser := UserFromMap(DecodeFields(EncodeFields(user.ToMap())))
	if restoredUser != user {
		t.Fatalf("user mismatch: got %+v, want %+v", restoredUser, user)
	}
	if restoredUser.DailyLimit() != 250 {
		t.Fatalf("daily limit = %d, want 250", restoredUser.DailyLimit())
	}

	chat := Chat{
		ChatID:       -100123,
		ChatName:     "JP",
		ChatUsername: "",
		MessageCount: 12,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	restoredChat := ChatFromMap(DecodeFields(EncodeFields(chat.ToMap())))
	if restoredChat != chat {
		t.Fatalf("chat mismatch: got %+v, want %+v", restoredChat, chat)
	}
}
