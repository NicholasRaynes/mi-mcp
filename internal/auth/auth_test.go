package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NicholasRaynes/mi-mcp/internal/config"
)

func TestProviders(t *testing.T) {
	tests := []struct {
		name      string
		cfg       config.AuthConfig
		checkReq  func(t *testing.T, req *http.Request)
		wantError bool
	}{
		{
			name: "none",
			cfg:  config.AuthConfig{Type: "none"},
			checkReq: func(t *testing.T, req *http.Request) {
				if req.Header.Get("Authorization") != "" {
					t.Errorf("unexpected Authorization header: %q", req.Header.Get("Authorization"))
				}
			},
		},
		{
			name: "api_key in header",
			cfg:  config.AuthConfig{Type: "api_key", In: "header", Name: "X-API-Key", Value: "k123"},
			checkReq: func(t *testing.T, req *http.Request) {
				if got := req.Header.Get("X-API-Key"); got != "k123" {
					t.Errorf("X-API-Key = %q, want k123", got)
				}
			},
		},
		{
			name: "api_key in query",
			cfg:  config.AuthConfig{Type: "api_key", In: "query", Name: "api_key", Value: "k456"},
			checkReq: func(t *testing.T, req *http.Request) {
				if got := req.URL.Query().Get("api_key"); got != "k456" {
					t.Errorf("query api_key = %q, want k456", got)
				}
				if got := req.URL.Query().Get("existing"); got != "1" {
					t.Errorf("existing query param lost: %q", got)
				}
			},
		},
		{
			name: "bearer",
			cfg:  config.AuthConfig{Type: "bearer", Token: "tok-abc"},
			checkReq: func(t *testing.T, req *http.Request) {
				if got := req.Header.Get("Authorization"); got != "Bearer tok-abc" {
					t.Errorf("Authorization = %q, want Bearer tok-abc", got)
				}
			},
		},
		{
			name: "basic",
			cfg:  config.AuthConfig{Type: "basic", Username: "alice", Password: "pw"},
			checkReq: func(t *testing.T, req *http.Request) {
				want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:pw"))
				if got := req.Header.Get("Authorization"); got != want {
					t.Errorf("Authorization = %q, want %q", got, want)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewProvider(tc.cfg, nil)
			if err != nil {
				t.Fatalf("NewProvider failed: %v", err)
			}
			req, err := http.NewRequest(http.MethodGet, "https://example.com/test?existing=1", nil)
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			if err := p.Apply(context.Background(), req); (err != nil) != tc.wantError {
				t.Fatalf("Apply err = %v, wantError=%v", err, tc.wantError)
			}
			tc.checkReq(t, req)
		})
	}
}

func TestOAuth2CachingAndPreExpiryRefresh(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm: %v", err)
		}
		if r.Form.Get("grant_type") != "client_credentials" {
			t.Errorf("grant_type = %q", r.Form.Get("grant_type"))
		}
		if r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "csec" {
			t.Errorf("unexpected client credentials")
		}
		if r.Form.Get("scope") != "read write" {
			t.Errorf("scope = %q, want 'read write'", r.Form.Get("scope"))
		}

		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("tok-%d", n),
			"token_type":   "Bearer",
			"expires_in":   120,
		})
	}))
	defer srv.Close()

	current := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	nowFn := func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		return current
	}
	advance := func(d time.Duration) {
		timeMu.Lock()
		defer timeMu.Unlock()
		current = current.Add(d)
	}

	pAny, err := NewProvider(config.AuthConfig{
		Type:         "oauth2",
		TokenURL:     srv.URL,
		ClientID:     "cid",
		ClientSecret: "csec",
		Scopes:       []string{"read", "write"},
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	p := pAny.(*OAuth2Provider)
	p.now = nowFn

	// Concurrent initial requests should share a single token fetch.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, "https://api.example.com", nil)
			if err := p.Apply(context.Background(), req); err != nil {
				t.Errorf("Apply failed: %v", err)
			}
			if got := req.Header.Get("Authorization"); got != "Bearer tok-1" {
				t.Errorf("Authorization = %q, want Bearer tok-1", got)
			}
		}()
	}
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", got)
	}

	// Still cached at +89s (120s TTL - 30s skew = 90s).
	advance(89 * time.Second)
	req, _ := http.NewRequest(http.MethodGet, "https://api.example.com", nil)
	if err := p.Apply(context.Background(), req); err != nil {
		t.Fatalf("Apply at +89s: %v", err)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer tok-1" {
		t.Errorf("at +89s Authorization = %q, want Bearer tok-1", got)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("token endpoint calls at +89s = %d, want 1", got)
	}

	// At +90s (within pre-expiry skew window), token must refresh.
	advance(1 * time.Second)
	req2, _ := http.NewRequest(http.MethodGet, "https://api.example.com", nil)
	if err := p.Apply(context.Background(), req2); err != nil {
		t.Fatalf("Apply at +90s: %v", err)
	}
	if got := req2.Header.Get("Authorization"); got != "Bearer tok-2" {
		t.Errorf("at +90s Authorization = %q, want Bearer tok-2", got)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("token endpoint calls at +90s = %d, want 2", got)
	}
}

func TestOAuth2ErrorDoesNotLeakSecret(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid_client", http.StatusUnauthorized)
	}))
	defer srv.Close()

	p, err := NewProvider(config.AuthConfig{
		Type:         "oauth2",
		TokenURL:     srv.URL,
		ClientID:     "cid",
		ClientSecret: "super-secret-value",
	}, srv.Client())
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}

	req, _ := http.NewRequest(http.MethodGet, "https://api.example.com", nil)
	err = p.Apply(context.Background(), req)
	if err == nil {
		t.Fatal("expected error from 401 token endpoint")
	}
	if got := err.Error(); got == "" || strings.Contains(got, "super-secret-value") {
		t.Errorf("error leaked secret or was empty: %q", got)
	}
}

func TestOAuth2ShortTTLAndEdgeCases(t *testing.T) {
	t.Run("short ttl clamps refresh skew to half ttl", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": fmt.Sprintf("short-%d", n),
				"expires_in":   10,
			})
		}))
		defer srv.Close()

		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		pAny, err := NewProvider(config.AuthConfig{
			Type:         "oauth2",
			TokenURL:     srv.URL,
			ClientID:     "cid",
			ClientSecret: "csec",
		}, srv.Client())
		if err != nil {
			t.Fatalf("NewProvider: %v", err)
		}
		p := pAny.(*OAuth2Provider)
		p.now = func() time.Time { return now }

		req, _ := http.NewRequest(http.MethodGet, "https://api.example.com", nil)
		if err := p.Apply(context.Background(), req); err != nil {
			t.Fatalf("first Apply: %v", err)
		}
		// At +4s (< 10s/2 = 5s), still cached.
		now = now.Add(4 * time.Second)
		if err := p.Apply(context.Background(), req); err != nil {
			t.Fatalf("second Apply: %v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("calls = %d, want 1", calls.Load())
		}
		// At +5s, refreshes.
		now = now.Add(1 * time.Second)
		if err := p.Apply(context.Background(), req); err != nil {
			t.Fatalf("third Apply: %v", err)
		}
		if calls.Load() != 2 {
			t.Fatalf("calls = %d, want 2", calls.Load())
		}
	})

	t.Run("missing access_token fails", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token_type":"Bearer"}`))
		}))
		defer srv.Close()

		p, err := NewProvider(config.AuthConfig{
			Type:         "oauth2",
			TokenURL:     srv.URL,
			ClientID:     "cid",
			ClientSecret: "csec",
		}, srv.Client())
		if err != nil {
			t.Fatalf("NewProvider: %v", err)
		}
		req, _ := http.NewRequest(http.MethodGet, "https://api.example.com", nil)
		if err := p.Apply(context.Background(), req); err == nil || !strings.Contains(err.Error(), "access_token") {
			t.Fatalf("expected missing access_token error, got %v", err)
		}
	})
}
