package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

type APIError struct {
	Method      string
	StatusCode  int
	Description string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram API %s failed (%d): %s", e.Method, e.StatusCode, e.Description)
}

type Update struct {
	UpdateID int64    `json:"update_id"`
	Message  *Message `json:"message"`
}

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type Chat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Username string `json:"username"`
}

type TextQuote struct {
	Text string `json:"text"`
}

type Message struct {
	MessageID      int64      `json:"message_id"`
	DateUnix       int64      `json:"date"`
	Chat           Chat       `json:"chat"`
	From           *User      `json:"from"`
	Text           string     `json:"text"`
	Quote          *TextQuote `json:"quote"`
	ReplyToMessage *Message   `json:"reply_to_message"`
}

func (m *Message) DateUTC() time.Time {
	return time.Unix(m.DateUnix, 0).UTC()
}

// ParseCommand parses "/cmd[@bot] [args]" into (command, args, ok).
func ParseCommand(text string) (string, string, bool) {
	if !strings.HasPrefix(text, "/") {
		return "", "", false
	}

	idx := strings.IndexAny(text, " \t\r\n")
	var token, args string
	if idx == -1 {
		token = text[1:]
	} else {
		token = text[1:idx]
		args = strings.TrimLeft(text[idx+1:], " \t\r\n")
	}
	if token == "" {
		return "", "", false
	}

	if at := strings.IndexByte(token, '@'); at != -1 {
		token = token[:at]
	}
	if token == "" {
		return "", "", false
	}
	return strings.ToLower(token), args, true
}

type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

type Client struct {
	baseURL    string
	httpClient *http.Client
}

func NewClient(token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Client{
		baseURL:    "https://api.telegram.org/bot" + token,
		httpClient: httpClient,
	}
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
}

func (c *Client) callJSON(ctx context.Context, method string, payload any) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/"+method, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var decoded apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return nil, fmt.Errorf("telegram %s decode response (status %d): %w", method, resp.StatusCode, err)
	}
	if resp.StatusCode >= 400 || !decoded.OK {
		desc := decoded.Description
		if desc == "" {
			desc = resp.Status
		}
		return nil, &APIError{Method: method, StatusCode: resp.StatusCode, Description: desc}
	}
	return decoded.Result, nil
}

func (c *Client) SendChatAction(ctx context.Context, chatID int64, action string) error {
	_, err := c.callJSON(ctx, "sendChatAction", map[string]any{
		"chat_id": chatID,
		"action":  action,
	})
	return err
}

func (c *Client) SendMessageDraft(ctx context.Context, chatID, draftID int64, text string) error {
	if draftID == 0 {
		draftID = 1
	}
	_, err := c.callJSON(ctx, "sendMessageDraft", map[string]any{
		"chat_id":  chatID,
		"draft_id": draftID,
		"text":     text,
	})
	return err
}

func (c *Client) SendMessage(ctx context.Context, chatID int64, text string, replyToMessageID int64) (int64, error) {
	payload := map[string]any{
		"chat_id":    chatID,
		"text":       text,
		"parse_mode": "HTML",
	}
	if replyToMessageID != 0 {
		payload["reply_parameters"] = map[string]any{"message_id": replyToMessageID}
	}

	raw, err := c.callJSON(ctx, "sendMessage", payload)
	if err != nil {
		return 0, err
	}
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	_ = json.Unmarshal(raw, &sent)
	return sent.MessageID, nil
}

func (c *Client) EditMessageMediaPhoto(
	ctx context.Context,
	chatID int64,
	messageID int64,
	photoBytes []byte,
	contentType string,
	caption string,
) error {
	if contentType == "" {
		contentType = "image/jpeg"
	}

	mediaJSON, err := json.Marshal(map[string]any{
		"type":       "photo",
		"media":      "attach://photo",
		"caption":    caption,
		"parse_mode": "HTML",
	})
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("chat_id", strconv.FormatInt(chatID, 10))
	_ = writer.WriteField("message_id", strconv.FormatInt(messageID, 10))
	_ = writer.WriteField("media", string(mediaJSON))

	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", `form-data; name="photo"; filename="image.jpg"`)
	partHeader.Set("Content-Type", contentType)
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		return err
	}
	if _, err := part.Write(photoBytes); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/editMessageMedia", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var decoded apiResponse
	if err := json.Unmarshal(respBody, &decoded); err != nil {
		return fmt.Errorf("telegram editMessageMedia decode (status %d): %w", resp.StatusCode, err)
	}
	if resp.StatusCode >= 400 || !decoded.OK {
		desc := decoded.Description
		if desc == "" {
			desc = resp.Status
		}
		return &APIError{Method: "editMessageMedia", StatusCode: resp.StatusCode, Description: desc}
	}
	return nil
}

func (c *Client) SetMyCommands(ctx context.Context, commands []BotCommand) (bool, error) {
	raw, err := c.callJSON(ctx, "setMyCommands", map[string]any{
		"commands": commands,
		"scope":    map[string]string{"type": "default"},
	})
	if err != nil {
		return false, err
	}
	var ok bool
	_ = json.Unmarshal(raw, &ok)
	return ok, nil
}

func (c *Client) SetWebhook(ctx context.Context, webhookURL, secretToken string, allowedUpdates []string) (bool, error) {
	payload := map[string]any{"url": webhookURL}
	if secretToken != "" {
		payload["secret_token"] = secretToken
	}
	if allowedUpdates != nil {
		payload["allowed_updates"] = allowedUpdates
	}
	raw, err := c.callJSON(ctx, "setWebhook", payload)
	if err != nil {
		return false, err
	}
	var ok bool
	_ = json.Unmarshal(raw, &ok)
	return ok, nil
}
