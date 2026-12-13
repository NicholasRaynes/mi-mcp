package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/NicholasRaynes/mi-mcp/internal/config"
)

const (
	defaultRefreshSkew    = 30 * time.Second
	maxTokenResponseBytes = 1 << 20
)

// Provider applies authentication credentials to an outgoing HTTP request.
type Provider interface {
	Apply(ctx context.Context, req *http.Request) error
}

// NewProvider constructs an auth Provider from configuration.
func NewProvider(cfg config.AuthConfig, httpClient *http.Client) (Provider, error) {
	switch cfg.Type {
	case "", "none":
		return noneProvider{}, nil
	case "api_key":
		return apiKeyProvider{
			in:    cfg.In,
			name:  cfg.Name,
			value: cfg.Value,
		}, nil
	case "bearer":
		return bearerProvider{token: cfg.Token}, nil
	case "basic":
		return basicProvider{
			username: cfg.Username,
			password: cfg.Password,
		}, nil
	case "oauth2":
		if httpClient == nil {
			httpClient = &http.Client{Timeout: 30 * time.Second}
		}
		return &OAuth2Provider{
			tokenURL:     cfg.TokenURL,
			clientID:     cfg.ClientID,
			clientSecret: cfg.ClientSecret,
			scopes:       append([]string(nil), cfg.Scopes...),
			httpClient:   httpClient,
			refreshSkew:  defaultRefreshSkew,
			now:          time.Now,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported auth type %q", cfg.Type)
	}
}

type noneProvider struct{}

func (noneProvider) Apply(context.Context, *http.Request) error {
	return nil
}

type apiKeyProvider struct {
	in    string
	name  string
	value string
}

func (p apiKeyProvider) Apply(_ context.Context, req *http.Request) error {
	switch p.in {
	case "header":
		req.Header.Set(p.name, p.value)
	case "query":
		q := req.URL.Query()
		q.Set(p.name, p.value)
		req.URL.RawQuery = q.Encode()
	default:
		return fmt.Errorf("unsupported api_key location %q", p.in)
	}
	return nil
}

type bearerProvider struct {
	token string
}

func (p bearerProvider) Apply(_ context.Context, req *http.Request) error {
	req.Header.Set("Authorization", "Bearer "+p.token)
	return nil
}

type basicProvider struct {
	username string
	password string
}

func (p basicProvider) Apply(_ context.Context, req *http.Request) error {
	req.SetBasicAuth(p.username, p.password)
	return nil
}

// OAuth2Provider implements the OAuth2 client_credentials grant with thread-safe caching and pre-expiry refresh.
type OAuth2Provider struct {
	tokenURL     string
	clientID     string
	clientSecret string
	scopes       []string
	httpClient   *http.Client
	refreshSkew  time.Duration
	now          func() time.Time

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

func (p *OAuth2Provider) Apply(ctx context.Context, req *http.Request) error {
	tok, err := p.getToken(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	return nil
}

func (p *OAuth2Provider) getToken(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.token != "" && p.now().Before(p.expiresAt) {
		return p.token, nil
	}
	return p.refreshLocked(ctx)
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

func (p *OAuth2Provider) refreshLocked(ctx context.Context) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", p.clientID)
	form.Set("client_secret", p.clientSecret)
	if len(p.scopes) > 0 {
		form.Set("scope", strings.Join(p.scopes, " "))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("oauth2 build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("oauth2 token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseBytes))
	if err != nil {
		return "", fmt.Errorf("oauth2 read token response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("oauth2 token endpoint returned HTTP %d", resp.StatusCode)
	}

	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", fmt.Errorf("oauth2 decode token response: %w", err)
	}
	if tr.AccessToken == "" {
		return "", errors.New("oauth2 token response missing access_token")
	}

	p.token = tr.AccessToken
	if tr.ExpiresIn > 0 {
		ttl := time.Duration(tr.ExpiresIn) * time.Second
		skew := p.refreshSkew
		if skew >= ttl {
			skew = ttl / 2
		}
		p.expiresAt = p.now().Add(ttl - skew)
	} else {
		p.expiresAt = time.Time{}
	}

	return p.token, nil
}
