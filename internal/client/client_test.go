package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/NicholasRaynes/mi-mcp/internal/auth"
	"github.com/NicholasRaynes/mi-mcp/internal/config"
)

func TestRESTClientExecute(t *testing.T) {
	t.Run("path query header and json body", func(t *testing.T) {
		var gotMethod, gotPath, gotQuery, gotHeader, gotAuth, gotContentType string
		var gotBody map[string]any

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.EscapedPath()
			gotQuery = r.URL.RawQuery
			gotHeader = r.Header.Get("X-Trace")
			gotAuth = r.Header.Get("Authorization")
			gotContentType = r.Header.Get("Content-Type")
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		authProvider, _ := auth.NewProvider(config.AuthConfig{Type: "bearer", Token: "t123"}, nil)
		c := NewRESTClient(config.APIConfig{
			BaseURL: srv.URL + "/v1",
			Timeout: 5 * time.Second,
			Headers: map[string]string{"X-Default": "yes"},
		}, authProvider, 1024)
		c.SetHTTPClient(srv.Client())

		tool := config.RESTTool{
			Name:     "update_item",
			Method:   "PATCH",
			Path:     "/orgs/{org}/items/{id}",
			BodyType: "json",
			Params: []config.Param{
				{Name: "org", In: "path", Type: "string", Required: true},
				{Name: "id", In: "path", Type: "string", Required: true},
				{Name: "dry_run", In: "query", Type: "boolean"},
				{Name: "X-Trace", In: "header", Type: "string"},
				{Name: "title", In: "body", Type: "string"},
			},
		}

		resp, err := c.Execute(context.Background(), tool, map[string]any{
			"org":     "acme/core",
			"id":      "42",
			"dry_run": true,
			"X-Trace": "trace-1",
			"title":   "New Title",
		})
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		if gotMethod != "PATCH" {
			t.Errorf("method = %q, want PATCH", gotMethod)
		}
		if gotPath != "/v1/orgs/acme%2Fcore/items/42" {
			t.Errorf("path = %q", gotPath)
		}
		if gotQuery != "dry_run=true" {
			t.Errorf("query = %q", gotQuery)
		}
		if gotHeader != "trace-1" {
			t.Errorf("X-Trace = %q", gotHeader)
		}
		if gotAuth != "Bearer t123" {
			t.Errorf("Authorization = %q", gotAuth)
		}
		if gotContentType != "application/json" {
			t.Errorf("Content-Type = %q", gotContentType)
		}
		if gotBody["title"] != "New Title" {
			t.Errorf("body = %#v", gotBody)
		}
		if string(resp.Body) != `{"ok":true}` || resp.Truncated {
			t.Errorf("resp = %+v", resp)
		}
	})

	t.Run("form body and truncation and http error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/form" {
				if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
					t.Errorf("Content-Type = %q", ct)
				}
				_ = r.ParseForm()
				_, _ = w.Write([]byte("name=" + r.Form.Get("name") + "-1234567890"))
				return
			}
			http.Error(w, "not found here", http.StatusNotFound)
		}))
		defer srv.Close()

		c := NewRESTClient(config.APIConfig{BaseURL: srv.URL}, nil, 10)
		c.SetHTTPClient(srv.Client())

		resp, err := c.Execute(context.Background(), config.RESTTool{
			Name:     "submit",
			Method:   "POST",
			Path:     "/form",
			BodyType: "form",
			Params:   []config.Param{{Name: "name", In: "body", Type: "string"}},
		}, map[string]any{"name": "alice"})
		if err != nil {
			t.Fatalf("Execute form failed: %v", err)
		}
		if !resp.Truncated || len(resp.Body) != 10 {
			t.Errorf("expected truncation to 10 bytes, got len=%d truncated=%v", len(resp.Body), resp.Truncated)
		}

		_, err = c.Execute(context.Background(), config.RESTTool{
			Name:   "missing",
			Method: "GET",
			Path:   "/missing",
		}, nil)
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 HTTPError, got %v", err)
		}
	})
}

func TestGraphQLClientExecute(t *testing.T) {
	t.Run("query with variables and custom header", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("method = %s, want POST", r.Method)
			}
			if got := r.Header.Get("X-Op"); got != "viewer" {
				t.Errorf("X-Op = %q, want viewer", got)
			}
			var req graphQLRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			if !strings.Contains(req.Query, "user(id: $id)") {
				t.Errorf("unexpected query: %q", req.Query)
			}
			if req.Variables["id"] != "u1" {
				t.Errorf("variables = %#v", req.Variables)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"user":{"id":"u1"}}}`))
		}))
		defer srv.Close()

		c := NewGraphQLClient(config.APIConfig{BaseURL: srv.URL}, nil, 4096)
		c.SetHTTPClient(srv.Client())

		resp, err := c.Execute(context.Background(), config.GraphQLOperation{
			Name:    "get_user",
			Type:    "query",
			Query:   `query($id: ID!) { user(id: $id) { id } }`,
			Headers: map[string]string{"X-Op": "viewer"},
		}, map[string]any{"id": "u1"})
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		if !strings.Contains(string(resp.Body), `"u1"`) {
			t.Errorf("unexpected body: %s", string(resp.Body))
		}
	})

	t.Run("graphql errors surfaced", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":null,"errors":[{"message":"unauthorized"}]}`))
		}))
		defer srv.Close()

		c := NewGraphQLClient(config.APIConfig{BaseURL: srv.URL}, nil, 4096)
		c.SetHTTPClient(srv.Client())

		_, err := c.Execute(context.Background(), config.GraphQLOperation{
			Name:  "secret",
			Query: `{ secret }`,
		}, nil)
		var gqlErr *GraphQLError
		if !errors.As(err, &gqlErr) {
			t.Fatalf("expected *GraphQLError, got %v", err)
		}
		if !strings.Contains(gqlErr.Error(), "unauthorized") {
			t.Errorf("error = %q, want unauthorized", gqlErr.Error())
		}
	})

	t.Run("graphql http 500 error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "upstream down", http.StatusBadGateway)
		}))
		defer srv.Close()

		c := NewGraphQLClient(config.APIConfig{BaseURL: srv.URL}, nil, 4096)
		c.SetHTTPClient(srv.Client())

		_, err := c.Execute(context.Background(), config.GraphQLOperation{
			Name:  "ping",
			Query: `{ ping }`,
		}, nil)
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadGateway {
			t.Fatalf("expected 502 HTTPError, got %v", err)
		}
	})
}

func TestRESTArrayQueryAndTimeout(t *testing.T) {
	t.Run("array query params and header precedence", func(t *testing.T) {
		var gotTags []string
		var gotHeader string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotTags = r.URL.Query()["tag"]
			gotHeader = r.Header.Get("X-Mode")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		c := NewRESTClient(config.APIConfig{
			BaseURL: srv.URL,
			Headers: map[string]string{"X-Mode": "api-default"},
		}, nil, 1024)
		c.SetHTTPClient(srv.Client())

		_, err := c.Execute(context.Background(), config.RESTTool{
			Name:    "search",
			Method:  "GET",
			Path:    "/search",
			Headers: map[string]string{"X-Mode": "tool-override"},
			Params: []config.Param{
				{Name: "tag", In: "query", Type: "array", ItemsType: "string"},
				{Name: "X-Mode", In: "header", Type: "string"},
			},
		}, map[string]any{
			"tag":    []any{"go", "mcp"},
			"X-Mode": "arg-override",
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if len(gotTags) != 2 || gotTags[0] != "go" || gotTags[1] != "mcp" {
			t.Errorf("gotTags = %v, want [go mcp]", gotTags)
		}
		if gotHeader != "arg-override" {
			t.Errorf("X-Mode = %q, want arg-override", gotHeader)
		}
	})

	t.Run("enforces http timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(150 * time.Millisecond)
			_, _ = w.Write([]byte(`{}`))
		}))
		defer srv.Close()

		c := NewRESTClient(config.APIConfig{
			BaseURL: srv.URL,
			Timeout: 30 * time.Millisecond,
		}, nil, 1024)

		_, err := c.Execute(context.Background(), config.RESTTool{
			Name:   "slow",
			Method: "GET",
			Path:   "/slow",
		}, nil)
		if err == nil {
			t.Fatal("expected timeout error, got nil")
		}
	})
}
