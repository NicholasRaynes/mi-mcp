package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/NicholasRaynes/mi-mcp/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func textFromResult(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatal("CallToolResult has empty Content")
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("Content[0] has type %T, want *mcp.TextContent", res.Content[0])
	}
	return tc.Text
}

func TestMCPServerToolsAndExecution(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/alice":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"login":"alice","role":"admin"}`))
		case "/users/missing":
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		case "/items":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"state":"` + r.URL.Query().Get("state") + `","limit":` + r.URL.Query().Get("limit") + `}`))
		case "/large":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(strings.Repeat("x", 128)))
		case "/utf8":
			w.Header().Set("Content-Type", "text/plain")
			// 3-byte UTF-8 runes; 64 bytes cuts mid-rune unless backed up to a rune boundary.
			_, _ = w.Write([]byte(strings.Repeat("€", 30)))
		case "/graphql":
			var req struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			if req.Variables["fail"] == true {
				_, _ = w.Write([]byte(`{"data":{"ping":"partial"},"errors":[{"message":"forbidden"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"echo":"` + req.Variables["msg"].(string) + `"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	cfg := &config.Config{
		Server: config.ServerConfig{
			Name:             "mi-mcp-test",
			Version:          "0.1.0",
			Transport:        "stdio",
			HTTP:             config.HTTPConfig{Listen: "127.0.0.1:8080", Path: "/mcp"},
			MaxResponseBytes: 64,
		},
		APIs: []config.APIConfig{
			{
				Name:    "demo",
				Type:    "rest",
				BaseURL: upstream.URL,
				Timeout: 5 * time.Second,
				Auth:    config.AuthConfig{Type: "none"},
				Tools: []config.RESTTool{
					{
						Name:        "get_user",
						Description: "Get user by login",
						Method:      "GET",
						Path:        "/users/{login}",
						BodyType:    "json",
						Params: []config.Param{
							{Name: "login", In: "path", Type: "string", Description: "User login", Required: true},
						},
					},
					{
						Name:        "list_items",
						Description: "List items with default and enum params",
						Method:      "GET",
						Path:        "/items",
						BodyType:    "json",
						Params: []config.Param{
							{Name: "state", In: "query", Type: "string", Default: "open", Enum: []any{"open", "closed"}},
							{Name: "limit", In: "query", Type: "integer", Default: 10},
						},
					},
					{
						Name:        "large_text",
						Description: "Return large text",
						Method:      "GET",
						Path:        "/large",
						BodyType:    "json",
					},
					{
						Name:        "utf8_text",
						Description: "Return multibyte UTF-8 text",
						Method:      "GET",
						Path:        "/utf8",
						BodyType:    "json",
					},
				},
			},
			{
				Name:    "gql",
				Type:    "graphql",
				BaseURL: upstream.URL + "/graphql",
				Timeout: 5 * time.Second,
				Auth:    config.AuthConfig{Type: "none"},
				Operations: []config.GraphQLOperation{
					{
						Name:        "echo",
						Description: "Echo message",
						Type:        "query",
						Query:       `query($msg: String!, $fail: Boolean) { echo(msg: $msg) }`,
						Variables: []config.Param{
							{Name: "msg", Type: "string", Required: true},
							{Name: "fail", Type: "boolean"},
						},
					},
				},
			},
		},
	}

	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	ctx := context.Background()
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatalf("server Connect: %v", err)
	}
	defer func() { _ = ss.Close() }()

	c := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.1.0"}, nil)
	cs, err := c.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	defer func() { _ = cs.Close() }()

	toolsRes, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(toolsRes.Tools) != 5 {
		t.Fatalf("got %d tools, want 5", len(toolsRes.Tools))
	}

	t.Run("rest success", func(t *testing.T) {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "demo_get_user",
			Arguments: map[string]any{"login": "alice"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected IsError=true: %v", res.Content)
		}
		text := textFromResult(t, res)
		if !strings.Contains(text, `"login": "alice"`) {
			t.Errorf("unexpected response: %s", text)
		}
	})

	t.Run("defaults enum type and unknown param validation", func(t *testing.T) {
		// Omitted params pick up defaults.
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "demo_list_items",
			Arguments: map[string]any{},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected error: %s", textFromResult(t, res))
		}
		if text := textFromResult(t, res); !strings.Contains(text, `"state": "open"`) || !strings.Contains(text, `"limit": 10`) {
			t.Errorf("defaults not applied: %s", text)
		}

		// Invalid enum value.
		badEnum, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "demo_list_items",
			Arguments: map[string]any{"state": "archived"},
		})
		if err != nil || !badEnum.IsError || !strings.Contains(textFromResult(t, badEnum), "validation_error") {
			t.Fatalf("expected enum validation_error, got err=%v res=%+v", err, badEnum)
		}

		// Wrong parameter type.
		badType, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "demo_list_items",
			Arguments: map[string]any{"limit": "ten"},
		})
		if err != nil || !badType.IsError || !strings.Contains(textFromResult(t, badType), "integer") {
			t.Fatalf("expected integer validation error, got err=%v res=%+v", err, badType)
		}

		// Unknown parameter rejected.
		unknown, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "demo_list_items",
			Arguments: map[string]any{"extra": true},
		})
		if err != nil || !unknown.IsError || !strings.Contains(textFromResult(t, unknown), "unknown parameter") {
			t.Fatalf("expected unknown parameter error, got err=%v res=%+v", err, unknown)
		}
	})

	t.Run("validation error surfaces as tool error", func(t *testing.T) {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "demo_get_user",
			Arguments: map[string]any{},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError {
			t.Fatal("expected IsError=true")
		}
		text := textFromResult(t, res)
		if !strings.Contains(text, "validation_error") || !strings.Contains(text, "login") {
			t.Errorf("unexpected error payload: %s", text)
		}
	})

	t.Run("http 404 surfaces structured http_error", func(t *testing.T) {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "demo_get_user",
			Arguments: map[string]any{"login": "missing"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError {
			t.Fatal("expected IsError=true")
		}
		text := textFromResult(t, res)
		if !strings.Contains(text, "http_error") || !strings.Contains(text, "404") {
			t.Errorf("unexpected error payload: %s", text)
		}
	})

	t.Run("large response and utf8 boundary truncated", func(t *testing.T) {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name: "demo_large_text",
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		text := textFromResult(t, res)
		if !strings.Contains(text, "truncated to 64 bytes") {
			t.Errorf("expected truncation notice, got: %s", text)
		}

		utfRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name: "demo_utf8_text",
		})
		if err != nil {
			t.Fatalf("CallTool utf8: %v", err)
		}
		utfText := textFromResult(t, utfRes)
		if !utf8.ValidString(utfText) {
			t.Errorf("truncated output is not valid UTF-8")
		}
	})

	t.Run("graphql success and error surfacing", func(t *testing.T) {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "gql_echo",
			Arguments: map[string]any{"msg": "hello"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected IsError=true")
		}
		text := textFromResult(t, res)
		if !strings.Contains(text, `"echo": "hello"`) {
			t.Errorf("unexpected graphql response: %s", text)
		}

		errRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "gql_echo",
			Arguments: map[string]any{"msg": "hello", "fail": true},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !errRes.IsError {
			t.Fatal("expected IsError=true on graphql errors")
		}
		errText := textFromResult(t, errRes)
		if !strings.Contains(errText, "graphql_error") || !strings.Contains(errText, "forbidden") {
			t.Errorf("unexpected graphql error payload: %s", errText)
		}
	})
}

func TestServeStreamableHTTP(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pong":true}`))
	}))
	defer upstream.Close()

	cfg := &config.Config{
		Server: config.ServerConfig{
			Name:             "mi-mcp-http",
			Version:          "0.1.0",
			Transport:        "streamable-http",
			HTTP:             config.HTTPConfig{Listen: "127.0.0.1:0", Path: "/mcp"},
			MaxResponseBytes: 1024,
		},
		APIs: []config.APIConfig{
			{
				Name:    "health",
				Type:    "rest",
				BaseURL: upstream.URL,
				Timeout: 5 * time.Second,
				Auth:    config.AuthConfig{Type: "none"},
				Tools: []config.RESTTool{
					{Name: "ping", Method: "GET", Path: "/ping", BodyType: "json"},
				},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logCh := make(chan string, 4)
	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, cfg, chanWriter(logCh))
	}()

	var endpoint string
	select {
	case line := <-logCh:
		if idx := strings.Index(line, "http://"); idx >= 0 {
			endpoint = strings.TrimSpace(line[idx:])
		}
	case err := <-errCh:
		t.Fatalf("Serve exited before logging endpoint: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not log listen URL in time")
	}
	if endpoint == "" {
		t.Fatal("Serve logged empty endpoint URL")
	}

	c := mcp.NewClient(&mcp.Implementation{Name: "http-client", Version: "0.1.0"}, nil)
	cs, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint}, nil)
	if err != nil {
		t.Fatalf("Connect streamable-http: %v", err)
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "health_ping"})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected error: %s", textFromResult(t, res))
	}
	if text := textFromResult(t, res); !strings.Contains(text, `"pong": true`) {
		t.Errorf("unexpected output: %s", text)
	}
	_ = cs.Close()

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Serve returned error on shutdown: %v", err)
	}
}

type chanWriter chan string

func (w chanWriter) Write(p []byte) (int, error) {
	w <- string(p)
	return len(p), nil
}
