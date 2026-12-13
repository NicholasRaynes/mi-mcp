package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/NicholasRaynes/mi-mcp/internal/auth"
	"github.com/NicholasRaynes/mi-mcp/internal/config"
)

// RESTClient executes configured REST endpoints against a base URL.
type RESTClient struct {
	baseClient
	baseURL string
}

// NewRESTClient creates a RESTClient for an API configuration.
func NewRESTClient(api config.APIConfig, authProvider auth.Provider, maxResponseBytes int) *RESTClient {
	return &RESTClient{
		baseClient: newBaseClient(api, authProvider, maxResponseBytes),
		baseURL:    strings.TrimRight(api.BaseURL, "/"),
	}
}

// Execute builds and sends an HTTP request for the given REST tool and validated arguments.
func (c *RESTClient) Execute(ctx context.Context, tool config.RESTTool, args map[string]any) (*Response, error) {
	resolvedPath := tool.Path
	queryParams := make([]struct {
		name string
		val  any
	}, 0)
	headerParams := make(map[string]string)
	bodyParams := make(map[string]any)

	for _, p := range tool.Params {
		val, exists := args[p.Name]
		if !exists || val == nil {
			if p.In == "path" {
				return nil, fmt.Errorf("missing required path parameter %q", p.Name)
			}
			continue
		}

		switch p.In {
		case "path":
			placeholder := "{" + p.Name + "}"
			resolvedPath = strings.ReplaceAll(resolvedPath, placeholder, url.PathEscape(formatScalar(val)))
		case "query":
			queryParams = append(queryParams, struct {
				name string
				val  any
			}{name: p.Name, val: val})
		case "header":
			headerParams[p.Name] = formatScalar(val)
		case "body":
			bodyParams[p.Name] = val
		}
	}

	u, err := url.Parse(c.baseURL + resolvedPath)
	if err != nil {
		return nil, fmt.Errorf("build request URL: %w", err)
	}
	if len(queryParams) > 0 {
		q := u.Query()
		for _, qp := range queryParams {
			addURLValue(q, qp.name, qp.val)
		}
		u.RawQuery = q.Encode()
	}

	var bodyReader io.Reader
	var contentType string
	if len(bodyParams) > 0 {
		switch tool.BodyType {
		case "form":
			form := url.Values{}
			for k, v := range bodyParams {
				addURLValue(form, k, v)
			}
			bodyReader = strings.NewReader(form.Encode())
			contentType = "application/x-www-form-urlencoded"
		default:
			encoded, err := json.Marshal(bodyParams)
			if err != nil {
				return nil, fmt.Errorf("marshal JSON body: %w", err)
			}
			bodyReader = bytes.NewReader(encoded)
			contentType = "application/json"
		}
	}

	req, err := http.NewRequestWithContext(ctx, tool.Method, u.String(), bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create HTTP request: %w", err)
	}

	applyHeaders(req.Header, c.defaultHeaders, tool.Headers, headerParams)
	if contentType != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", contentType)
	}
	if err := c.auth.Apply(ctx, req); err != nil {
		return nil, fmt.Errorf("apply auth: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute %s %s: %w", tool.Method, resolvedPath, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, truncated, err := readBounded(resp.Body, c.maxResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Body:       body,
			Truncated:  truncated,
		}
	}

	return &Response{
		StatusCode:  resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Body:        body,
		Truncated:   truncated,
	}, nil
}
