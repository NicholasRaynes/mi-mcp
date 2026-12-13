package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/NicholasRaynes/mi-mcp/internal/auth"
	"github.com/NicholasRaynes/mi-mcp/internal/config"
)

const maxGraphQLReadBytes = 4 << 20

type baseClient struct {
	httpClient       *http.Client
	auth             auth.Provider
	defaultHeaders   map[string]string
	maxResponseBytes int
}

func newBaseClient(api config.APIConfig, authProvider auth.Provider, maxResponseBytes int) baseClient {
	timeout := api.Timeout
	if timeout <= 0 {
		timeout = config.DefaultTimeout
	}
	if maxResponseBytes <= 0 {
		maxResponseBytes = config.DefaultMaxResponseBytes
	}
	if authProvider == nil {
		authProvider, _ = auth.NewProvider(config.AuthConfig{Type: "none"}, nil)
	}
	return baseClient{
		httpClient:       &http.Client{Timeout: timeout},
		auth:             authProvider,
		defaultHeaders:   api.Headers,
		maxResponseBytes: maxResponseBytes,
	}
}

// SetHTTPClient overrides the underlying HTTP client (useful for testing).
func (c *baseClient) SetHTTPClient(hc *http.Client) {
	if hc != nil {
		c.httpClient = hc
	}
}

// Response represents a bounded HTTP response from a configured API.
type Response struct {
	StatusCode  int
	ContentType string
	Body        []byte
	Truncated   bool
}

// HTTPError represents a non-2xx HTTP response from an upstream API.
type HTTPError struct {
	StatusCode int
	Status     string
	Body       []byte
	Truncated  bool
}

func (e *HTTPError) Error() string {
	if len(e.Body) == 0 {
		return fmt.Sprintf("HTTP %d (%s)", e.StatusCode, e.Status)
	}
	return fmt.Sprintf("HTTP %d (%s): %s", e.StatusCode, e.Status, strings.TrimSpace(string(e.Body)))
}

// GraphQLErrorItem represents a single entry in a GraphQL "errors" array.
type GraphQLErrorItem struct {
	Message    string         `json:"message"`
	Locations  []any          `json:"locations,omitempty"`
	Path       []any          `json:"path,omitempty"`
	Extensions map[string]any `json:"extensions,omitempty"`
}

// GraphQLError represents a GraphQL response containing one or more errors.
type GraphQLError struct {
	Errors []GraphQLErrorItem
	Data   json.RawMessage
}

func (e *GraphQLError) Error() string {
	if len(e.Errors) == 0 {
		return "graphql error"
	}
	msgs := make([]string, 0, len(e.Errors))
	for _, item := range e.Errors {
		if item.Message != "" {
			msgs = append(msgs, item.Message)
		}
	}
	if len(msgs) == 0 {
		return "graphql error"
	}
	return "graphql error: " + strings.Join(msgs, "; ")
}

func readBounded(r io.Reader, limit int) ([]byte, bool, error) {
	if limit <= 0 {
		limit = 32 * 1024
	}
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > limit {
		return data[:limit], true, nil
	}
	return data, false, nil
}

func capBytes(b []byte, alreadyTruncated bool, limit int) ([]byte, bool) {
	if len(b) > limit {
		return b[:limit], true
	}
	return b, alreadyTruncated
}

func addURLValue(vals url.Values, key string, v any) {
	if items, ok := v.([]any); ok {
		for _, item := range items {
			vals.Add(key, formatScalar(item))
		}
		return
	}
	vals.Set(key, formatScalar(v))
}

func applyHeaders(dst http.Header, headers ...map[string]string) {
	for _, m := range headers {
		for k, v := range m {
			dst.Set(k, v)
		}
	}
}

func formatScalar(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case json.Number:
		return val.String()
	case bool:
		return strconv.FormatBool(val)
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	default:
		return fmt.Sprint(val)
	}
}
