package images

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxImageBytes = 10 * 1024 * 1024
	userAgent     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

type Provider struct {
	apiKey     string
	cx         string
	httpClient *http.Client
}

func NewProvider(apiKey, cx string, httpClient *http.Client) *Provider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Provider{apiKey: apiKey, cx: cx, httpClient: httpClient}
}

// LookupCandidates returns up to 3 candidate image URLs for a clean Japanese visual query.
func (p *Provider) LookupCandidates(ctx context.Context, query string) []string {
	query = strings.TrimSpace(query)
	if p.apiKey == "" || p.cx == "" || query == "" {
		return nil
	}
	q := url.Values{
		"q":          {query},
		"cx":         {p.cx},
		"key":        {p.apiKey},
		"searchType": {"image"},
		"num":        {"3"},
		"safe":       {"active"},
		"lr":         {"lang_ja"},
		"hl":         {"ja"},
		"gl":         {"jp"},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://customsearch.googleapis.com/customsearch/v1?"+q.Encode(), nil)
	if err != nil {
		return nil
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		log.Printf("Network error fetching image for '%s': %v", query, err)
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		log.Printf("Image search HTTP %d for '%s'", resp.StatusCode, query)
		return nil
	}
	var data struct {
		Items []struct {
			Link string `json:"link"`
			Mime string `json:"mime"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		log.Printf("Failed decoding image search for '%s': %v", query, err)
		return nil
	}

	urls := make([]string, 0, len(data.Items))
	for _, item := range data.Items {
		link := strings.TrimSpace(item.Link)
		if link == "" {
			continue
		}
		lowerLink := strings.ToLower(link)
		if strings.Contains(strings.ToLower(item.Mime), "svg") || strings.HasSuffix(lowerLink, ".svg") {
			continue
		}
		urls = append(urls, link)
	}
	return urls
}

// FetchImage searches for up to 3 candidates and downloads the first working photo.
func (p *Provider) FetchImage(ctx context.Context, query string) ([]byte, string, bool) {
	for _, u := range p.LookupCandidates(ctx, query) {
		if data, ct, ok := p.Download(ctx, u); ok {
			return data, ct, true
		}
	}
	return nil, "", false
}

func (p *Provider) Download(ctx context.Context, imageURL string) ([]byte, string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return nil, "", false
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		log.Printf("Failed downloading image '%s': %v", imageURL, err)
		return nil, "", false
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		log.Printf("Image download HTTP %d for '%s'", resp.StatusCode, imageURL)
		return nil, "", false
	}

	ct := resp.Header.Get("Content-Type")
	if semi := strings.IndexByte(ct, ';'); semi != -1 {
		ct = ct[:semi]
	}
	ct = strings.TrimSpace(strings.ToLower(ct))
	if ct != "" && (!strings.HasPrefix(ct, "image/") || strings.Contains(ct, "svg")) {
		log.Printf("Skipping image '%s': unsupported content-type %q", imageURL, ct)
		return nil, "", false
	}
	if ct == "" {
		ct = "image/jpeg"
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxImageBytes {
		log.Printf("Skipping image '%s': invalid size (%d bytes, err=%v)", imageURL, len(data), err)
		return nil, "", false
	}
	return data, ct, true
}
