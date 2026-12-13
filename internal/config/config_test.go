package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadBytesWithLookup(t *testing.T) {
	env := map[string]string{
		"API_HOST":      "api.example.com",
		"API_TOKEN":     "secret-token",
		"CLIENT_ID":     "my-client",
		"CLIENT_SECRET": "my-secret",
	}
	lookup := func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}

	t.Run("valid rest and graphql config with defaults and env expansion", func(t *testing.T) {
		raw := `
apis:
  - name: users
    type: rest
    base_url: https://${API_HOST}/v1
    headers:
      X-Env: "${API_TOKEN}"
    auth:
      type: bearer
      token: ${API_TOKEN}
    tools:
      - name: get_user
        description: Fetch a user
        method: get
        path: /users/{id}
        params:
          - name: id
            in: path
            type: string
  - name: graph
    type: graphql
    base_url: https://${API_HOST}/graphql
    auth:
      type: oauth2
      token_url: https://${API_HOST}/oauth/token
      client_id: ${CLIENT_ID}
      client_secret: ${CLIENT_SECRET}
      scopes: ["read:all"]
    operations:
      - name: viewer
        query: "query { viewer { id } }"
`
		cfg, err := loadBytesWithLookup([]byte(raw), lookup)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if cfg.Server.Name != DefaultServerName {
			t.Errorf("server.name = %q, want %q", cfg.Server.Name, DefaultServerName)
		}
		if cfg.Server.Transport != DefaultTransport {
			t.Errorf("server.transport = %q, want %q", cfg.Server.Transport, DefaultTransport)
		}
		if cfg.Server.HTTP.Listen != DefaultHTTPListen {
			t.Errorf("server.http.listen = %q, want %q", cfg.Server.HTTP.Listen, DefaultHTTPListen)
		}
		if cfg.Server.MaxResponseBytes != DefaultMaxResponseBytes {
			t.Errorf("server.max_response_bytes = %d, want %d", cfg.Server.MaxResponseBytes, DefaultMaxResponseBytes)
		}

		restAPI := cfg.APIs[0]
		if restAPI.BaseURL != "https://api.example.com/v1" {
			t.Errorf("rest base_url = %q", restAPI.BaseURL)
		}
		if restAPI.Timeout != 30*time.Second {
			t.Errorf("rest timeout = %v, want 30s", restAPI.Timeout)
		}
		if restAPI.Auth.Token != "secret-token" {
			t.Errorf("rest token = %q", restAPI.Auth.Token)
		}
		if restAPI.Tools[0].Method != "GET" {
			t.Errorf("method = %q, want GET", restAPI.Tools[0].Method)
		}
		if !restAPI.Tools[0].Params[0].Required {
			t.Errorf("path param should default required=true")
		}

		gqlAPI := cfg.APIs[1]
		if gqlAPI.Operations[0].Type != "query" {
			t.Errorf("operation type = %q, want query", gqlAPI.Operations[0].Type)
		}
	})

	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "empty config",
			yaml:    "   \n",
			wantErr: "empty",
		},
		{
			name: "unknown yaml field",
			yaml: `
apis: []
unknown_field: true
`,
			wantErr: "unknown_field",
		},
		{
			name: "missing env var",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    auth:
      type: bearer
      token: ${MISSING_TOKEN}
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: `required environment variable "MISSING_TOKEN" is not set`,
		},
		{
			name: "unclosed env placeholder",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com/${UNCLOSED
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: "unclosed environment variable placeholder",
		},
		{
			name: "invalid env var name",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com/${123BAD}
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: `invalid environment variable name "123BAD"`,
		},
		{
			name: "unsupported transport",
			yaml: `
server:
  transport: sse
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: "server.transport",
		},
		{
			name: "invalid listen address",
			yaml: `
server:
  http:
    listen: not-a-host-port
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: "server.http.listen",
		},
		{
			name: "no apis configured",
			yaml: `
apis: []
`,
			wantErr: "at least one API",
		},
		{
			name: "duplicate api names",
			yaml: `
apis:
  - name: dup
    type: rest
    base_url: https://a.example.com
    tools:
      - name: ping
        method: GET
        path: /ping
  - name: dup
    type: rest
    base_url: https://b.example.com
    tools:
      - name: pong
        method: GET
        path: /pong
`,
			wantErr: "duplicate API name",
		},
		{
			name: "mcp tool name collision across apis",
			yaml: `
apis:
  - name: foo_bar
    type: rest
    base_url: https://a.example.com
    tools:
      - name: baz
        method: GET
        path: /baz
  - name: foo
    type: rest
    base_url: https://b.example.com
    tools:
      - name: bar_baz
        method: GET
        path: /baz
`,
			wantErr: `collides with another tool`,
		},
		{
			name: "rest api with operations instead of tools",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    operations:
      - name: q
        query: "{ ok }"
`,
			wantErr: "must define tools, not operations",
		},
		{
			name: "graphql api with tools instead of operations",
			yaml: `
apis:
  - name: test
    type: graphql
    base_url: https://api.example.com/graphql
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: "must define operations, not tools",
		},
		{
			name: "path placeholder missing param",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    tools:
      - name: item
        method: GET
        path: /items/{id}
`,
			wantErr: "placeholder {id} has no matching param",
		},
		{
			name: "declared path param missing from path",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    tools:
      - name: item
        method: GET
        path: /items
        params:
          - name: id
            in: path
            type: string
`,
			wantErr: "not present in path",
		},
		{
			name: "body param on GET request",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    tools:
      - name: item
        method: GET
        path: /items
        params:
          - name: filter
            in: body
            type: string
`,
			wantErr: "not allowed on GET",
		},
		{
			name: "api_key auth missing in",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    auth:
      type: api_key
      name: X-API-Key
      value: abc
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: "apis[0].auth.in",
		},
		{
			name: "oauth2 missing client_secret",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    auth:
      type: oauth2
      token_url: https://auth.example.com/token
      client_id: cid
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: "client_secret",
		},
		{
			name: "invalid param type",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    tools:
      - name: ping
        method: GET
        path: /ping
        params:
          - name: count
            in: query
            type: int
`,
			wantErr: "unsupported type",
		},
		{
			name: "multiple yaml documents rejected",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    tools:
      - name: ping
        method: GET
        path: /ping
---
apis: []
`,
			wantErr: "multiple YAML documents",
		},
		{
			name: "bearer missing token",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    auth:
      type: bearer
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: "apis[0].auth.token",
		},
		{
			name: "basic missing password",
			yaml: `
apis:
  - name: test
    type: rest
    base_url: https://api.example.com
    auth:
      type: basic
      username: alice
    tools:
      - name: ping
        method: GET
        path: /ping
`,
			wantErr: "apis[0].auth.password",
		},
		{
			name: "graphql missing query",
			yaml: `
apis:
  - name: test
    type: graphql
    base_url: https://api.example.com/graphql
    operations:
      - name: viewer
        type: query
`,
			wantErr: "operations[0].query",
		},
		{
			name: "graphql variable with in field rejected",
			yaml: `
apis:
  - name: test
    type: graphql
    base_url: https://api.example.com/graphql
    operations:
      - name: viewer
        query: "{ viewer { id } }"
        variables:
          - name: id
            in: query
            type: string
`,
			wantErr: "variables[0].in",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadBytesWithLookup([]byte(tc.yaml), lookup)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}
