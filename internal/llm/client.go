package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	ModelName          = "gemini-helium"
	notJapaneseMessage = "Я пояснюю тільки японські слова."
)

const explainSystemPrompt = `You are a specialized Japanese-Ukrainian dictionary bot.
The user gives a Japanese word, kanji, kana, romaji, phrase, or grammar pattern.

If the input is clearly NOT Japanese (neither kanji/kana, nor romaji of a Japanese word, nor Japanese grammar), output EXACTLY two lines:
Я пояснюю тільки японські слова.
[IMG: NONE]

Otherwise, output PLAIN TEXT ONLY (no Markdown, no HTML tags, keep the explanation concise and total answer under 800 characters) in this EXACT structure:
Word [reading in hiragana; for a single standalone kanji: kunyomi in hiragana / onyomi in katakana] – Translation1, Translation2, Translation3

Concise explanation in Ukrainian covering the main meanings and nuances.

Japanese example → Ukrainian translation
(1 to 3 short examples, one per line)

[IMG: query OR NONE]

RULES:
- Always use the Kovalenko system for Japanese terms in Ukrainian (し→ші, ち→чі, つ→цу, じ→джі, じゅ→джю, じゃ→джя; e.g., Хірошіма, джюдо, шінкансен).
- The VERY LAST line MUST be "[IMG: NONE]" OR "[IMG: <concise Japanese visual search query>]".
- Put a visual search query ONLY for concrete visual nouns hard to explain via text alone (food, tools, plants, traditional clothing, animals, architecture, places, historical or fictional characters, mahjong terms).
- Make the query short, specific, and visual in Japanese (append 写真 for real-world photos, or 牌/イラスト for mahjong/characters; NEVER use とは or dictionary terms). Examples: "[IMG: 寿司 料理 写真]", "[IMG: 新幹線 電車 写真]", "[IMG: 麻雀 国士無双 牌]".
- For abstract concepts, verbs, adjectives, adverbs, common everyday concepts, grammar, or particles, ALWAYS output "[IMG: NONE]".`

var generationConfig = map[string]any{
	"temperature":     0.1,
	"maxOutputTokens": 750,
	"thinkingConfig": map[string]any{
		"thinkingLevel": "MINIMAL",
	},
}

type TokenSource interface {
	GetToken(ctx context.Context) (string, error)
}

type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Gemini API error (%d): %s", e.Code, e.Message)
}

type WordResponse struct {
	Answer     string
	ImageQuery string
}

type Config struct {
	UseVertexAI bool
	ProjectID   string
	Location    string
	APIKey      string
	Model       string
	MaxAttempts int
	RetryDelay  time.Duration
}

type Client struct {
	cfg        Config
	tokens     TokenSource
	httpClient *http.Client
}

func NewClient(cfg Config, tokens TokenSource, httpClient *http.Client) *Client {
	if cfg.Location == "" {
		cfg.Location = "global"
	}
	if cfg.Model == "" {
		cfg.Model = ModelName
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.RetryDelay <= 0 {
		cfg.RetryDelay = 2 * time.Second
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{cfg: cfg, tokens: tokens, httpClient: httpClient}
}

func (c *Client) Explain(ctx context.Context, word string) (WordResponse, error) {
	return c.ExplainStream(ctx, word, nil)
}

// ExplainStream streams the explanation via Vertex AI / Gemini SSE and calls onPartial
// with clean user-facing text (hiding the trailing [IMG: ...] control line).
func (c *Client) ExplainStream(ctx context.Context, word string, onPartial func(text string)) (WordResponse, error) {
	var rawText string
	var err error

	for attempt := 1; attempt <= c.cfg.MaxAttempts; attempt++ {
		emitted := false
		rawText, err = c.streamGenerateContent(ctx, word, func(accumulated string) {
			if onPartial == nil {
				return
			}
			visible := stripPartialImageLine(accumulated)
			if visible != "" {
				emitted = true
				onPartial(visible)
			}
		})
		if err == nil {
			break
		}
		var apiErr *APIError
		if !emitted && errors.As(err, &apiErr) && apiErr.Code >= 500 && attempt < c.cfg.MaxAttempts {
			log.Printf("Transient Gemini 5xx error (%d), retry %d/%d", apiErr.Code, attempt, c.cfg.MaxAttempts)
			select {
			case <-ctx.Done():
				return WordResponse{}, ctx.Err()
			case <-time.After(c.cfg.RetryDelay):
			}
			continue
		}
		return WordResponse{}, err
	}

	if strings.TrimSpace(rawText) == "" {
		return WordResponse{}, errors.New("empty response from Gemini")
	}

	answer, imgQuery := parseStreamedOutput(rawText)
	if answer == "" {
		return WordResponse{}, errors.New("empty response from Gemini")
	}
	return WordResponse{Answer: answer, ImageQuery: imgQuery}, nil
}

func (c *Client) streamGenerateContent(ctx context.Context, word string, onUpdate func(accumulated string)) (string, error) {
	endpoint, authHeader, err := c.buildStreamEndpoint(ctx)
	if err != nil {
		return "", err
	}

	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": explainSystemPrompt}},
		},
		"contents": []map[string]any{
			{"role": "user", "parts": []map[string]string{{"text": word}}},
		},
		"generationConfig": generationConfig,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		respBytes, _ := io.ReadAll(resp.Body)
		return "", parseAPIError(resp.StatusCode, respBytes)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var sb strings.Builder
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		dataJSON := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataJSON == "" || dataJSON == "[DONE]" {
			continue
		}

		var chunk struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal([]byte(dataJSON), &chunk); err != nil {
			continue
		}
		if len(chunk.Candidates) == 0 {
			continue
		}
		appended := false
		for _, part := range chunk.Candidates[0].Content.Parts {
			if part.Text != "" {
				sb.WriteString(part.Text)
				appended = true
			}
		}
		if appended && onUpdate != nil {
			onUpdate(sb.String())
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return sb.String(), nil
}

func (c *Client) buildStreamEndpoint(ctx context.Context) (string, string, error) {
	if c.cfg.UseVertexAI {
		if c.cfg.ProjectID == "" {
			return "", "", errors.New("GOOGLE_CLOUD_PROJECT is not set")
		}
		host := "aiplatform.googleapis.com"
		if c.cfg.Location != "global" {
			host = c.cfg.Location + "-aiplatform.googleapis.com"
		}
		endpoint := fmt.Sprintf(
			"https://%s/v1/projects/%s/locations/%s/publishers/google/models/%s:streamGenerateContent?alt=sse",
			host, c.cfg.ProjectID, c.cfg.Location, c.cfg.Model,
		)
		tok, err := c.tokens.GetToken(ctx)
		if err != nil {
			return "", "", err
		}
		return endpoint, "Bearer " + tok, nil
	}

	if c.cfg.APIKey == "" {
		return "", "", errors.New("GEMINI_API_KEY is not set")
	}
	endpoint := fmt.Sprintf(
		"https://generativelanguage.googleapis.com/v1beta/models/%s:streamGenerateContent?alt=sse&key=%s",
		c.cfg.Model, url.QueryEscape(c.cfg.APIKey),
	)
	return endpoint, "", nil
}

func parseAPIError(statusCode int, respBytes []byte) error {
	var errBody struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	code := statusCode
	msg := string(respBytes)
	if json.Unmarshal(respBytes, &errBody) == nil && errBody.Error.Message != "" {
		if errBody.Error.Code != 0 {
			code = errBody.Error.Code
		}
		msg = errBody.Error.Message
	}
	return &APIError{Code: code, Message: msg}
}

// stripPartialImageLine hides a trailing complete or partial "[IMG: ..." line during streaming.
func stripPartialImageLine(raw string) string {
	idx := strings.LastIndexByte(raw, '\n')
	if idx == -1 {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "[") {
			return ""
		}
		return strings.TrimRight(raw, " \t\r\n")
	}
	lastLine := strings.TrimSpace(raw[idx+1:])
	if strings.HasPrefix(lastLine, "[") {
		return strings.TrimRight(raw[:idx], " \t\r\n")
	}
	return strings.TrimRight(raw, " \t\r\n")
}

// parseStreamedOutput separates the trailing "[IMG: ...]" control line from the user answer.
func parseStreamedOutput(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}

	lines := strings.Split(trimmed, "\n")
	last := strings.TrimSpace(lines[len(lines)-1])

	if strings.HasPrefix(strings.ToUpper(last), "[IMG:") && strings.HasSuffix(last, "]") {
		inner := strings.TrimSpace(last[len("[IMG:") : len(last)-1])
		body := strings.TrimSpace(strings.Join(lines[:len(lines)-1], "\n"))
		if strings.EqualFold(inner, "NONE") || body == notJapaneseMessage {
			return body, ""
		}
		return body, inner
	}
	return trimmed, ""
}
