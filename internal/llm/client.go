package llm

import (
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

If the input is clearly NOT Japanese (neither kanji/kana, nor romaji of a Japanese word, nor Japanese grammar):
set is_japanese = false, should_search_image = false, header = "", explanation = "", examples = [].

Otherwise set is_japanese = true and fill:
- header: "Word [reading in hiragana; for a single standalone kanji: kunyomi in hiragana / onyomi in katakana] – Translation1, Translation2, Translation3"
- explanation: concise Ukrainian explanation covering the main meanings and nuances (plain text only, no Markdown or HTML tags).
- examples: 1 to 3 short examples in format "Japanese sentence → Ukrainian translation".
- should_search_image: true ONLY for concrete visual nouns hard to explain via text alone (food, tools, plants, traditional clothing, animals, architecture, places, historical or fictional characters, mahjong terms); otherwise false (common nouns, abstract concepts, verbs, adjectives, adverbs, grammar, particles).

Keep total text concise (under 800 characters).
Always use the Kovalenko system for Japanese terms in Ukrainian (し→ші, ち→чі, つ→цу, じ→джі, じゅ→джю, じゃ→джя; e.g., Хірошіма, джюдо, шінкансен).`

var generationConfig = map[string]any{
	"temperature":     0.1,
	"maxOutputTokens": 750,
	"thinkingConfig": map[string]any{
		"thinkingLevel": "MINIMAL",
	},
	"responseMimeType": "application/json",
	"responseSchema": map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"is_japanese": map[string]any{"type": "BOOLEAN"},
			"header":      map[string]any{"type": "STRING"},
			"explanation": map[string]any{"type": "STRING"},
			"examples": map[string]any{
				"type":  "ARRAY",
				"items": map[string]any{"type": "STRING"},
			},
			"should_search_image": map[string]any{"type": "BOOLEAN"},
		},
		"required": []string{
			"is_japanese",
			"header",
			"explanation",
			"examples",
			"should_search_image",
		},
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
	Answer            string `json:"answer"`
	ShouldSearchImage bool   `json:"should_search_image"`
}

type structuredResponse struct {
	IsJapanese        bool     `json:"is_japanese"`
	Header            string   `json:"header"`
	Explanation       string   `json:"explanation"`
	Examples          []string `json:"examples"`
	ShouldSearchImage bool     `json:"should_search_image"`
}

func (r structuredResponse) formatAnswer() string {
	if !r.IsJapanese {
		return notJapaneseMessage
	}
	var sections []string
	if h := strings.TrimSpace(r.Header); h != "" {
		sections = append(sections, h)
	}
	if e := strings.TrimSpace(r.Explanation); e != "" {
		sections = append(sections, e)
	}
	var exLines []string
	for _, ex := range r.Examples {
		if s := strings.TrimSpace(ex); s != "" {
			exLines = append(exLines, s)
		}
	}
	if len(exLines) > 0 {
		sections = append(sections, strings.Join(exLines, "\n"))
	}
	return strings.Join(sections, "\n\n")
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
	var rawText string
	var err error
	for attempt := 1; attempt <= c.cfg.MaxAttempts; attempt++ {
		rawText, err = c.generateContent(ctx, word)
		if err == nil {
			break
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Code >= 500 && attempt < c.cfg.MaxAttempts {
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

	if rawText == "" {
		return WordResponse{}, errors.New("empty response from Gemini")
	}

	var parsed structuredResponse
	if err := json.Unmarshal([]byte(rawText), &parsed); err != nil {
		log.Printf("Error parsing JSON response (%v); returning raw text", err)
		return WordResponse{Answer: rawText, ShouldSearchImage: false}, nil
	}

	answer := parsed.formatAnswer()
	if answer == "" {
		return WordResponse{Answer: rawText, ShouldSearchImage: false}, nil
	}
	return WordResponse{
		Answer:            answer,
		ShouldSearchImage: parsed.IsJapanese && parsed.ShouldSearchImage,
	}, nil
}

func (c *Client) generateContent(ctx context.Context, word string) (string, error) {
	var endpoint string
	var authHeader string

	if c.cfg.UseVertexAI {
		if c.cfg.ProjectID == "" {
			return "", errors.New("GOOGLE_CLOUD_PROJECT is not set")
		}
		host := "aiplatform.googleapis.com"
		if c.cfg.Location != "global" {
			host = c.cfg.Location + "-aiplatform.googleapis.com"
		}
		endpoint = fmt.Sprintf(
			"https://%s/v1/projects/%s/locations/%s/publishers/google/models/%s:generateContent",
			host, c.cfg.ProjectID, c.cfg.Location, c.cfg.Model,
		)
		tok, err := c.tokens.GetToken(ctx)
		if err != nil {
			return "", err
		}
		authHeader = "Bearer " + tok
	} else {
		if c.cfg.APIKey == "" {
			return "", errors.New("GEMINI_API_KEY is not set")
		}
		endpoint = fmt.Sprintf(
			"https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s",
			c.cfg.Model, url.QueryEscape(c.cfg.APIKey),
		)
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
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	if resp.StatusCode >= 400 {
		var errBody struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		code := resp.StatusCode
		msg := string(respBytes)
		if json.Unmarshal(respBytes, &errBody) == nil && errBody.Error.Message != "" {
			if errBody.Error.Code != 0 {
				code = errBody.Error.Code
			}
			msg = errBody.Error.Message
		}
		return "", &APIError{Code: code, Message: msg}
	}

	var genResp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &genResp); err != nil {
		return "", err
	}
	if len(genResp.Candidates) == 0 {
		return "", errors.New("empty response from Gemini")
	}

	var sb strings.Builder
	for _, part := range genResp.Candidates[0].Content.Parts {
		sb.WriteString(part.Text)
	}
	text := sb.String()
	if text == "" {
		return "", errors.New("empty response from Gemini")
	}
	return text, nil
}
