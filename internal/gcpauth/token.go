package gcpauth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	metadataTokenURL   = "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token"
	oauthTokenURL      = "https://oauth2.googleapis.com/token"
	cloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"
)

// TokenProvider fetches and caches Google Cloud OAuth2 bearer tokens using only the Go stdlib.
// On Cloud Run it reads from the local GCE Metadata Server (~2ms).
// Locally it signs a JWT from GOOGLE_APPLICATION_CREDENTIALS or falls back to gcloud CLI.
type TokenProvider struct {
	httpClient *http.Client

	mu               sync.Mutex
	token            string
	expiresAt        time.Time
	metadataDisabled bool
}

func NewTokenProvider(httpClient *http.Client) *TokenProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &TokenProvider{httpClient: httpClient}
}

func (p *TokenProvider) GetToken(ctx context.Context) (string, error) {
	if envToken := os.Getenv("GCP_ACCESS_TOKEN"); envToken != "" {
		return envToken, nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.token != "" && time.Now().Before(p.expiresAt) {
		return p.token, nil
	}

	if !p.metadataDisabled {
		if tok, expIn, err := p.fetchFromMetadata(ctx); err == nil {
			p.token = tok
			p.expiresAt = time.Now().Add(refreshMargin(expIn))
			return p.token, nil
		}
		p.metadataDisabled = true
	}

	if credPath := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"); credPath != "" {
		tok, expIn, err := p.fetchFromServiceAccountFile(ctx, credPath)
		if err != nil {
			return "", err
		}
		p.token = tok
		p.expiresAt = time.Now().Add(refreshMargin(expIn))
		return p.token, nil
	}

	tok, err := fetchFromGcloud(ctx)
	if err != nil {
		return "", err
	}
	p.token = tok
	p.expiresAt = time.Now().Add(45 * time.Minute)
	return p.token, nil
}

func refreshMargin(expiresInSeconds int) time.Duration {
	if expiresInSeconds <= 180 {
		return 60 * time.Second
	}
	return time.Duration(expiresInSeconds-120) * time.Second
}

func (p *TokenProvider) fetchFromMetadata(ctx context.Context) (string, int, error) {
	metaCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(metaCtx, http.MethodGet, metadataTokenURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Metadata-Flavor", "Google")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("metadata server status %d", resp.StatusCode)
	}

	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", 0, err
	}
	if body.AccessToken == "" {
		return "", 0, errors.New("empty access_token from metadata server")
	}
	return body.AccessToken, body.ExpiresIn, nil
}

func (p *TokenProvider) fetchFromServiceAccountFile(ctx context.Context, path string) (string, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", 0, fmt.Errorf("read service account file: %w", err)
	}

	var sa struct {
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
		TokenURI    string `json:"token_uri"`
	}
	if err := json.Unmarshal(raw, &sa); err != nil {
		return "", 0, fmt.Errorf("parse service account json: %w", err)
	}
	if sa.ClientEmail == "" || sa.PrivateKey == "" {
		return "", 0, errors.New("service account json missing client_email or private_key")
	}
	tokenURI := sa.TokenURI
	if tokenURI == "" {
		tokenURI = oauthTokenURL
	}

	assertion, err := signServiceAccountJWT(sa.ClientEmail, sa.PrivateKey, tokenURI)
	if err != nil {
		return "", 0, err
	}

	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("oauth token exchange failed (%d): %s", resp.StatusCode, string(respBytes))
	}

	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(respBytes, &out); err != nil {
		return "", 0, err
	}
	if out.AccessToken == "" {
		return "", 0, errors.New("empty access_token from oauth2")
	}
	return out.AccessToken, out.ExpiresIn, nil
}

func signServiceAccountJWT(email, pemKey, audience string) (string, error) {
	block, _ := pem.Decode([]byte(pemKey))
	if block == nil {
		return "", errors.New("failed to decode service account private key PEM")
	}

	var rsaKey *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		var ok bool
		rsaKey, ok = parsed.(*rsa.PrivateKey)
		if !ok {
			return "", errors.New("service account private key is not RSA")
		}
	} else if parsed, err2 := x509.ParsePKCS1PrivateKey(block.Bytes); err2 == nil {
		rsaKey = parsed
	} else {
		return "", fmt.Errorf("parse private key: %w", err)
	}

	now := time.Now().Unix()
	headerJSON := `{"alg":"RS256","typ":"JWT"}`
	claimsJSON, err := json.Marshal(map[string]any{
		"iss":   email,
		"scope": cloudPlatformScope,
		"aud":   audience,
		"iat":   now,
		"exp":   now + 3600,
	})
	if err != nil {
		return "", err
	}

	enc := base64.RawURLEncoding
	signingInput := enc.EncodeToString([]byte(headerJSON)) + "." + enc.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign jwt: %w", err)
	}
	return signingInput + "." + enc.EncodeToString(sig), nil
}

func fetchFromGcloud(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "gcloud", "auth", "print-access-token")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("gcloud auth print-access-token: %w", err)
	}
	tok := strings.TrimSpace(string(out))
	if tok == "" {
		return "", errors.New("empty token from gcloud")
	}
	return tok, nil
}
