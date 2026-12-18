package firestore

import (
	"context"
	"strconv"
	"time"
)

type UserRepository struct {
	client     *Client
	collection string
}

func NewUserRepository(client *Client, collection string) *UserRepository {
	return &UserRepository{client: client, collection: collection}
}

func (r *UserRepository) GetUser(ctx context.Context, userID int64) (*User, error) {
	m, err := r.client.GetDocument(ctx, r.collection, strconv.FormatInt(userID, 10))
	if err != nil || m == nil {
		return nil, err
	}
	u := UserFromMap(m)
	return &u, nil
}

func (r *UserRepository) CreateUser(ctx context.Context, u User) error {
	return r.client.SetDocument(ctx, r.collection, strconv.FormatInt(u.UserID, 10), u.ToMap())
}

func (r *UserRepository) UpdateUser(ctx context.Context, u User) error {
	return r.client.UpdateDocument(ctx, r.collection, strconv.FormatInt(u.UserID, 10), u.ToMap())
}

func (r *UserRepository) DeleteUser(ctx context.Context, userID int64) error {
	return r.client.DeleteDocument(ctx, r.collection, strconv.FormatInt(userID, 10))
}

func (r *UserRepository) IncrementRequestCount(ctx context.Context, userID, delta int64) error {
	return r.client.CommitIncrement(
		ctx,
		r.collection,
		strconv.FormatInt(userID, 10),
		map[string]int64{
			"request_count":           delta,
			"total_requests_lifetime": delta,
		},
		map[string]any{"updated_at": time.Now().UTC()},
	)
}

func (r *UserRepository) ResetDailyLimit(ctx context.Context, userID int64) error {
	return r.client.UpdateDocument(ctx, r.collection, strconv.FormatInt(userID, 10), map[string]any{
		"request_count": int64(0),
		"updated_at":    time.Now().UTC(),
	})
}

func (r *UserRepository) SetRole(ctx context.Context, userID int64, role UserRole) error {
	limit := RoleLimits[RoleUser]
	if l, ok := RoleLimits[role]; ok {
		limit = l
	}
	return r.client.UpdateDocument(ctx, r.collection, strconv.FormatInt(userID, 10), map[string]any{
		"role":        string(role),
		"daily_limit": limit,
		"updated_at":  time.Now().UTC(),
	})
}

func (r *UserRepository) ListTopUsersByRequests(ctx context.Context, limit int) ([]User, error) {
	rows, err := r.client.RunQuery(ctx, r.collection, "total_requests_lifetime", true, limit)
	if err != nil {
		return nil, err
	}
	users := make([]User, len(rows))
	for i, row := range rows {
		users[i] = UserFromMap(row)
	}
	return users, nil
}

func (r *UserRepository) ListTopUsersByDailyRequests(ctx context.Context, limit int) ([]User, error) {
	rows, err := r.client.RunQuery(ctx, r.collection, "request_count", true, limit)
	if err != nil {
		return nil, err
	}
	users := make([]User, len(rows))
	for i, row := range rows {
		users[i] = UserFromMap(row)
	}
	return users, nil
}

type ChatRepository struct {
	client     *Client
	collection string
}

func NewChatRepository(client *Client, collection string) *ChatRepository {
	return &ChatRepository{client: client, collection: collection}
}

func (r *ChatRepository) GetChat(ctx context.Context, chatID int64) (*Chat, error) {
	m, err := r.client.GetDocument(ctx, r.collection, strconv.FormatInt(chatID, 10))
	if err != nil || m == nil {
		return nil, err
	}
	c := ChatFromMap(m)
	return &c, nil
}

func (r *ChatRepository) CreateChat(ctx context.Context, c Chat) error {
	return r.client.SetDocument(ctx, r.collection, strconv.FormatInt(c.ChatID, 10), c.ToMap())
}

func (r *ChatRepository) UpdateChat(ctx context.Context, c Chat) error {
	return r.client.UpdateDocument(ctx, r.collection, strconv.FormatInt(c.ChatID, 10), c.ToMap())
}

func (r *ChatRepository) IncrementMessageCount(ctx context.Context, chatID, delta int64) error {
	return r.client.CommitIncrement(
		ctx,
		r.collection,
		strconv.FormatInt(chatID, 10),
		map[string]int64{"message_count": delta},
		map[string]any{"updated_at": time.Now().UTC()},
	)
}

func (r *ChatRepository) ListChats(ctx context.Context, limit int) ([]Chat, error) {
	rows, err := r.client.RunQuery(ctx, r.collection, "", false, limit)
	if err != nil {
		return nil, err
	}
	chats := make([]Chat, len(rows))
	for i, row := range rows {
		chats[i] = ChatFromMap(row)
	}
	return chats, nil
}

func (r *ChatRepository) ListTopChatsByMessages(ctx context.Context, limit int) ([]Chat, error) {
	rows, err := r.client.RunQuery(ctx, r.collection, "message_count", true, limit)
	if err != nil {
		return nil, err
	}
	chats := make([]Chat, len(rows))
	for i, row := range rows {
		chats[i] = ChatFromMap(row)
	}
	return chats, nil
}
