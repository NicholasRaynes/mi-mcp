package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/NicholasRaynes/mi-mcp/internal/auth"
	"github.com/NicholasRaynes/mi-mcp/internal/config"
)

// GraphQLClient executes GraphQL queries and mutations against an endpoint.
type GraphQLClient struct {
	baseClient
	endpoint string
}

// NewGraphQLClient creates a GraphQLClient for an API configuration.
func NewGraphQLClient(api config.APIConfig, authProvider auth.Provider, maxResponseBytes int) *GraphQLClient {
	return &GraphQLClient{
		baseClient: newBaseClient(api, authProvider, maxResponseBytes),
		endpoint:   api.BaseURL,
	}
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphQLResponse struct {
	Data   json.RawMessage    `json:"data"`
	Errors []GraphQLErrorItem `json:"errors"`
}

// Execute sends a GraphQL operation with variables and returns the bounded response or GraphQL errors.
func (c *GraphQLClient) Execute(ctx context.Context, op config.GraphQLOperation, variables map[string]any) (*Response, error) {
	payload, err := json.Marshal(graphQLRequest{
		Query:     op.Query,
		Variables: variables,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal graphql request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create graphql HTTP request: %w", err)
	}

	applyHeaders(req.Header, c.defaultHeaders, op.Headers)
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	if err := c.auth.Apply(ctx, req); err != nil {
		return nil, fmt.Errorf("apply auth: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute graphql operation %q: %w", op.Name, err)
	}
	defer func() { _ = resp.Body.Close() }()

	readLimit := max(c.maxResponseBytes, maxGraphQLReadBytes)
	raw, readTruncated, err := readBounded(resp.Body, readLimit)
	if err != nil {
		return nil, fmt.Errorf("read graphql response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, truncated := capBytes(raw, readTruncated, c.maxResponseBytes)
		return nil, &HTTPError{
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
			Body:       body,
			Truncated:  truncated,
		}
	}

	var envelope graphQLResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		if readTruncated {
			return nil, fmt.Errorf("graphql response exceeded %d bytes and could not be decoded", readLimit)
		}
		return nil, fmt.Errorf("decode graphql response: %w", err)
	}

	if len(envelope.Errors) > 0 {
		return nil, &GraphQLError{
			Errors: envelope.Errors,
			Data:   envelope.Data,
		}
	}

	body, truncated := capBytes(raw, readTruncated, c.maxResponseBytes)

	return &Response{
		StatusCode:  resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Body:        body,
		Truncated:   truncated,
	}, nil
}
