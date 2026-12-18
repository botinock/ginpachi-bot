package firestore

import "time"

type UserRole string

const (
	RoleUser        UserRole = "user"
	RolePremiumUser UserRole = "premium_user"
	RoleAdmin       UserRole = "admin"
)

var RoleLimits = map[UserRole]int64{
	RoleUser:        50,
	RolePremiumUser: 250,
	RoleAdmin:       1000,
}

func ValidRole(raw string) (UserRole, bool) {
	r := UserRole(raw)
	_, ok := RoleLimits[r]
	return r, ok
}

type User struct {
	UserID                int64
	Username              string
	Role                  UserRole
	RequestCount          int64
	TotalRequestsLifetime int64
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

func (u User) DailyLimit() int64 {
	if limit, ok := RoleLimits[u.Role]; ok {
		return limit
	}
	return RoleLimits[RoleUser]
}

func (u User) ToMap() map[string]any {
	var username any
	if u.Username != "" {
		username = u.Username
	}
	return map[string]any{
		"user_id":                 u.UserID,
		"username":                username,
		"role":                    string(u.Role),
		"request_count":           u.RequestCount,
		"total_requests_lifetime": u.TotalRequestsLifetime,
		"created_at":              u.CreatedAt.UTC(),
		"updated_at":              u.UpdatedAt.UTC(),
		"daily_limit":             u.DailyLimit(),
	}
}

func UserFromMap(m map[string]any) User {
	role := RoleUser
	if r, ok := ValidRole(asString(m["role"])); ok {
		role = r
	}
	return User{
		UserID:                asInt64(m["user_id"]),
		Username:              asString(m["username"]),
		Role:                  role,
		RequestCount:          asInt64(m["request_count"]),
		TotalRequestsLifetime: asInt64(m["total_requests_lifetime"]),
		CreatedAt:             asTime(m["created_at"]),
		UpdatedAt:             asTime(m["updated_at"]),
	}
}

type Chat struct {
	ChatID       int64
	ChatName     string
	ChatUsername string
	MessageCount int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (c Chat) ToMap() map[string]any {
	var name, username any
	if c.ChatName != "" {
		name = c.ChatName
	}
	if c.ChatUsername != "" {
		username = c.ChatUsername
	}
	return map[string]any{
		"chat_id":       c.ChatID,
		"chat_name":     name,
		"chat_username": username,
		"message_count": c.MessageCount,
		"created_at":    c.CreatedAt.UTC(),
		"updated_at":    c.UpdatedAt.UTC(),
	}
}

func ChatFromMap(m map[string]any) Chat {
	return Chat{
		ChatID:       asInt64(m["chat_id"]),
		ChatName:     asString(m["chat_name"]),
		ChatUsername: asString(m["chat_username"]),
		MessageCount: asInt64(m["message_count"]),
		CreatedAt:    asTime(m["created_at"]),
		UpdatedAt:    asTime(m["updated_at"]),
	}
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func asTime(v any) time.Time {
	if t, ok := v.(time.Time); ok {
		return t.UTC()
	}
	return time.Now().UTC()
}
