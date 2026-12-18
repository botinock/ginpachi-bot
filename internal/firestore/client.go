package firestore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type TokenSource interface {
	GetToken(ctx context.Context) (string, error)
}

type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("firestore REST error (%d): %s", e.StatusCode, e.Message)
}

func EncodeValue(v any) map[string]any {
	if v == nil {
		return map[string]any{"nullValue": nil}
	}
	switch val := v.(type) {
	case bool:
		return map[string]any{"booleanValue": val}
	case int:
		return map[string]any{"integerValue": strconv.Itoa(val)}
	case int64:
		return map[string]any{"integerValue": strconv.FormatInt(val, 10)}
	case float64:
		return map[string]any{"doubleValue": val}
	case time.Time:
		return map[string]any{"timestampValue": val.UTC().Format(time.RFC3339Nano)}
	case string:
		return map[string]any{"stringValue": val}
	case map[string]any:
		return map[string]any{"mapValue": map[string]any{"fields": EncodeFields(val)}}
	case []any:
		arr := make([]any, len(val))
		for i, item := range val {
			arr[i] = EncodeValue(item)
		}
		return map[string]any{"arrayValue": map[string]any{"values": arr}}
	default:
		return map[string]any{"stringValue": fmt.Sprint(val)}
	}
}

func EncodeFields(data map[string]any) map[string]any {
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = EncodeValue(v)
	}
	return out
}

func DecodeValue(v map[string]any) any {
	if _, ok := v["nullValue"]; ok {
		return nil
	}
	if b, ok := v["booleanValue"].(bool); ok {
		return b
	}
	if s, ok := v["integerValue"].(string); ok {
		n, _ := strconv.ParseInt(s, 10, 64)
		return n
	}
	if f, ok := v["doubleValue"].(float64); ok {
		return f
	}
	if ts, ok := v["timestampValue"].(string); ok {
		t, err := time.Parse(time.RFC3339Nano, ts)
		if err == nil {
			return t.UTC()
		}
	}
	if s, ok := v["stringValue"].(string); ok {
		return s
	}
	if mv, ok := v["mapValue"].(map[string]any); ok {
		if fields, ok := mv["fields"].(map[string]any); ok {
			return DecodeFields(fields)
		}
		return map[string]any{}
	}
	if av, ok := v["arrayValue"].(map[string]any); ok {
		vals, _ := av["values"].([]any)
		out := make([]any, len(vals))
		for i, item := range vals {
			if m, ok := item.(map[string]any); ok {
				out[i] = DecodeValue(m)
			}
		}
		return out
	}
	return nil
}

func DecodeFields(fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields))
	for k, raw := range fields {
		if m, ok := raw.(map[string]any); ok {
			out[k] = DecodeValue(m)
		}
	}
	return out
}

type Client struct {
	docPrefix  string
	baseURL    string
	tokens     TokenSource
	httpClient *http.Client
}

func NewClient(projectID, databaseID string, tokens TokenSource, httpClient *http.Client) *Client {
	if databaseID == "" {
		databaseID = "(default)"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	prefix := fmt.Sprintf("projects/%s/databases/%s/documents", projectID, databaseID)
	return &Client{
		docPrefix:  prefix,
		baseURL:    "https://firestore.googleapis.com/v1/" + prefix,
		tokens:     tokens,
		httpClient: httpClient,
	}
}

func (c *Client) doRequest(ctx context.Context, method, reqURL string, body any) (int, []byte, error) {
	token, err := c.tokens.GetToken(ctx)
	if err != nil {
		return 0, nil, err
	}

	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, reqURL, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, respBytes, nil
}

func (c *Client) GetDocument(ctx context.Context, collection, docID string) (map[string]any, error) {
	u := fmt.Sprintf("%s/%s/%s", c.baseURL, collection, docID)
	status, data, err := c.doRequest(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, nil
	}
	if status >= 400 {
		return nil, &APIError{StatusCode: status, Message: string(data)}
	}
	var doc struct {
		Fields map[string]any `json:"fields"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return DecodeFields(doc.Fields), nil
}

func (c *Client) SetDocument(ctx context.Context, collection, docID string, fields map[string]any) error {
	u := fmt.Sprintf("%s/%s/%s", c.baseURL, collection, docID)
	status, data, err := c.doRequest(ctx, http.MethodPatch, u, map[string]any{
		"fields": EncodeFields(fields),
	})
	if err != nil {
		return err
	}
	if status >= 400 {
		return &APIError{StatusCode: status, Message: string(data)}
	}
	return nil
}

func (c *Client) UpdateDocument(ctx context.Context, collection, docID string, fields map[string]any) error {
	q := url.Values{}
	for k := range fields {
		q.Add("updateMask.fieldPaths", k)
	}
	q.Set("currentDocument.exists", "true")
	u := fmt.Sprintf("%s/%s/%s?%s", c.baseURL, collection, docID, q.Encode())

	status, data, err := c.doRequest(ctx, http.MethodPatch, u, map[string]any{
		"fields": EncodeFields(fields),
	})
	if err != nil {
		return err
	}
	if status >= 400 {
		return &APIError{StatusCode: status, Message: string(data)}
	}
	return nil
}

func (c *Client) DeleteDocument(ctx context.Context, collection, docID string) error {
	u := fmt.Sprintf("%s/%s/%s", c.baseURL, collection, docID)
	status, data, err := c.doRequest(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	if status >= 400 && status != http.StatusNotFound {
		return &APIError{StatusCode: status, Message: string(data)}
	}
	return nil
}

func (c *Client) CommitIncrement(
	ctx context.Context,
	collection, docID string,
	increments map[string]int64,
	setFields map[string]any,
) error {
	mask := make([]string, 0, len(setFields))
	for k := range setFields {
		mask = append(mask, k)
	}
	transforms := make([]map[string]any, 0, len(increments))
	for field, amount := range increments {
		transforms = append(transforms, map[string]any{
			"fieldPath": field,
			"increment": map[string]any{"integerValue": strconv.FormatInt(amount, 10)},
		})
	}

	write := map[string]any{
		"update": map[string]any{
			"name":   fmt.Sprintf("%s/%s/%s", c.docPrefix, collection, docID),
			"fields": EncodeFields(setFields),
		},
		"updateMask":       map[string]any{"fieldPaths": mask},
		"updateTransforms": transforms,
		"currentDocument":  map[string]any{"exists": true},
	}

	status, data, err := c.doRequest(ctx, http.MethodPost, c.baseURL+":commit", map[string]any{
		"writes": []any{write},
	})
	if err != nil {
		return err
	}
	if status >= 400 {
		return &APIError{StatusCode: status, Message: string(data)}
	}
	return nil
}

func (c *Client) RunQuery(ctx context.Context, collection, orderBy string, descending bool, limit int) ([]map[string]any, error) {
	sq := map[string]any{
		"from":  []map[string]string{{"collectionId": collection}},
		"limit": limit,
	}
	if orderBy != "" {
		dir := "ASCENDING"
		if descending {
			dir = "DESCENDING"
		}
		sq["orderBy"] = []map[string]any{
			{"field": map[string]string{"fieldPath": orderBy}, "direction": dir},
		}
	}

	status, data, err := c.doRequest(ctx, http.MethodPost, c.baseURL+":runQuery", map[string]any{
		"structuredQuery": sq,
	})
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return nil, &APIError{StatusCode: status, Message: string(data)}
	}

	var rows []struct {
		Document *struct {
			Fields map[string]any `json:"fields"`
		} `json:"document"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}

	results := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		if r.Document != nil && r.Document.Fields != nil {
			results = append(results, DecodeFields(r.Document.Fields))
		}
	}
	return results, nil
}
