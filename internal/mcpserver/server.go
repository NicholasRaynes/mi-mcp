package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/NicholasRaynes/mi-mcp/internal/auth"
	"github.com/NicholasRaynes/mi-mcp/internal/client"
	"github.com/NicholasRaynes/mi-mcp/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// New builds an MCP server and registers all tools and operations from cfg.
func New(cfg *config.Config) (*mcp.Server, error) {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    cfg.Server.Name,
		Version: cfg.Server.Version,
	}, nil)

	maxBytes := cfg.Server.MaxResponseBytes
	if maxBytes <= 0 {
		maxBytes = config.DefaultMaxResponseBytes
	}

	for _, api := range cfg.APIs {
		authProvider, err := auth.NewProvider(api.Auth, &http.Client{Timeout: api.Timeout})
		if err != nil {
			return nil, fmt.Errorf("init auth for API %q: %w", api.Name, err)
		}

		switch api.Type {
		case "rest":
			restClient := client.NewRESTClient(api, authProvider, maxBytes)
			for _, tool := range api.Tools {
				registerRESTTool(srv, api.Name, tool, restClient, maxBytes)
			}
		case "graphql":
			gqlClient := client.NewGraphQLClient(api, authProvider, maxBytes)
			for _, op := range api.Operations {
				registerGraphQLTool(srv, api.Name, op, gqlClient, maxBytes)
			}
		default:
			return nil, fmt.Errorf("unsupported API type %q for %q", api.Type, api.Name)
		}
	}

	return srv, nil
}

// Serve runs the configured MCP server using stdio or streamable-http transport.
func Serve(ctx context.Context, cfg *config.Config, logOut io.Writer) error {
	srv, err := New(cfg)
	if err != nil {
		return err
	}

	switch cfg.Server.Transport {
	case "stdio":
		return srv.Run(ctx, &mcp.StdioTransport{})
	case "streamable-http":
		ln, err := net.Listen("tcp", cfg.Server.HTTP.Listen)
		if err != nil {
			return fmt.Errorf("listen %s: %w", cfg.Server.HTTP.Listen, err)
		}

		handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
			return srv
		}, nil)

		mux := http.NewServeMux()
		mux.Handle(cfg.Server.HTTP.Path, handler)

		httpSrv := &http.Server{
			Handler:           mux,
			ReadHeaderTimeout: 10 * time.Second,
		}

		if logOut != nil {
			_, _ = fmt.Fprintf(logOut, "mi-mcp streamable-http listening on http://%s%s\n", ln.Addr().String(), cfg.Server.HTTP.Path)
		}

		errCh := make(chan error, 1)
		go func() {
			err := httpSrv.Serve(ln)
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
				return
			}
			errCh <- nil
		}()

		select {
		case err := <-errCh:
			return err
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(shutdownCtx)
			return <-errCh
		}
	default:
		return fmt.Errorf("unsupported transport %q", cfg.Server.Transport)
	}
}

func registerRESTTool(srv *mcp.Server, apiName string, tool config.RESTTool, restClient *client.RESTClient, maxBytes int) {
	desc := tool.Description
	if desc == "" {
		desc = fmt.Sprintf("%s %s", tool.Method, tool.Path)
	}

	srv.AddTool(&mcp.Tool{
		Name:        apiName + "_" + tool.Name,
		Description: desc,
		InputSchema: buildInputSchema(tool.Params),
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, err := parseAndValidateArgs(req.Params.Arguments, tool.Params)
		if err != nil {
			return errorResult("validation_error", err.Error(), nil), nil
		}

		resp, err := restClient.Execute(ctx, tool, args)
		if err != nil {
			return clientErrorResult(err, maxBytes), nil
		}
		return textResult(formatResponse(resp, maxBytes)), nil
	})
}

func registerGraphQLTool(srv *mcp.Server, apiName string, op config.GraphQLOperation, gqlClient *client.GraphQLClient, maxBytes int) {
	desc := op.Description
	if desc == "" {
		desc = fmt.Sprintf("GraphQL %s %s", op.Type, op.Name)
	}

	srv.AddTool(&mcp.Tool{
		Name:        apiName + "_" + op.Name,
		Description: desc,
		InputSchema: buildInputSchema(op.Variables),
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		vars, err := parseAndValidateArgs(req.Params.Arguments, op.Variables)
		if err != nil {
			return errorResult("validation_error", err.Error(), nil), nil
		}

		resp, err := gqlClient.Execute(ctx, op, vars)
		if err != nil {
			return clientErrorResult(err, maxBytes), nil
		}
		return textResult(formatResponse(resp, maxBytes)), nil
	})
}

func buildInputSchema(params []config.Param) map[string]any {
	properties := make(map[string]any, len(params))
	var required []string

	for _, p := range params {
		prop := map[string]any{
			"type": p.Type,
		}
		if p.Description != "" {
			prop["description"] = p.Description
		}
		if p.Default != nil {
			prop["default"] = p.Default
		}
		if len(p.Enum) > 0 {
			prop["enum"] = p.Enum
		}
		if p.Type == "array" && p.ItemsType != "" {
			prop["items"] = map[string]any{"type": p.ItemsType}
		}
		properties[p.Name] = prop
		if p.Required {
			required = append(required, p.Name)
		}
	}

	schema := map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func parseAndValidateArgs(raw json.RawMessage, params []config.Param) (map[string]any, error) {
	args := make(map[string]any)
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&args); err != nil {
			return nil, fmt.Errorf("invalid arguments JSON: %w", err)
		}
		if args == nil {
			args = make(map[string]any)
		}
	}

	paramByName := make(map[string]config.Param, len(params))
	for _, p := range params {
		paramByName[p.Name] = p
	}
	for k := range args {
		if _, ok := paramByName[k]; !ok {
			return nil, fmt.Errorf("unknown parameter %q", k)
		}
	}

	for _, p := range params {
		val, ok := args[p.Name]
		if !ok || val == nil {
			if p.Default != nil {
				args[p.Name] = p.Default
				val = p.Default
			} else if p.Required {
				return nil, fmt.Errorf("missing required parameter %q", p.Name)
			} else {
				continue
			}
		}

		if err := validateParamValue(p, val); err != nil {
			return nil, err
		}
	}

	return args, nil
}

func validateParamValue(p config.Param, val any) error {
	switch p.Type {
	case "string":
		if _, ok := val.(string); !ok {
			return fmt.Errorf("parameter %q must be a string", p.Name)
		}
	case "boolean":
		if _, ok := val.(bool); !ok {
			return fmt.Errorf("parameter %q must be a boolean", p.Name)
		}
	case "integer":
		if !isIntegerValue(val) {
			return fmt.Errorf("parameter %q must be an integer", p.Name)
		}
	case "number":
		if !isNumberValue(val) {
			return fmt.Errorf("parameter %q must be a number", p.Name)
		}
	case "array":
		if _, ok := val.([]any); !ok {
			return fmt.Errorf("parameter %q must be an array", p.Name)
		}
	case "object":
		if _, ok := val.(map[string]any); !ok {
			return fmt.Errorf("parameter %q must be an object", p.Name)
		}
	}

	if len(p.Enum) > 0 {
		matched := false
		for _, allowed := range p.Enum {
			if enumEqual(val, allowed) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("parameter %q must be one of %v", p.Name, p.Enum)
		}
	}
	return nil
}

func isIntegerValue(val any) bool {
	switch v := val.(type) {
	case int, int64:
		return true
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0) && v == math.Trunc(v)
	case json.Number:
		if _, err := v.Int64(); err == nil {
			return true
		}
		f, err := strconv.ParseFloat(v.String(), 64)
		return err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f)
	default:
		return false
	}
}

func isNumberValue(val any) bool {
	switch v := val.(type) {
	case int, int64, float64:
		return true
	case json.Number:
		_, err := v.Float64()
		return err == nil
	default:
		return false
	}
}

func enumEqual(a, b any) bool {
	if isNumberValue(a) && isNumberValue(b) {
		af, aok := toFloat64(a)
		bf, bok := toFloat64(b)
		return aok && bok && af == bf
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func formatResponse(resp *client.Response, maxBytes int) string {
	body := resp.Body
	truncated := resp.Truncated

	if !truncated && json.Valid(body) {
		var buf bytes.Buffer
		if err := json.Indent(&buf, body, "", "  "); err == nil {
			body = buf.Bytes()
		}
	}

	if len(body) > maxBytes {
		body = truncateUTF8(body, maxBytes)
		truncated = true
	}

	out := string(body)
	if truncated {
		out += fmt.Sprintf("\n... [truncated to %d bytes]", maxBytes)
	}
	return out
}

func clientErrorResult(err error, maxBytes int) *mcp.CallToolResult {
	var httpErr *client.HTTPError
	if errors.As(err, &httpErr) {
		bodyText := string(truncateUTF8(httpErr.Body, maxBytes))
		details := map[string]any{
			"status_code": httpErr.StatusCode,
			"body":        bodyText,
		}
		if httpErr.Truncated || len(httpErr.Body) > len(bodyText) {
			details["truncated"] = true
		}
		return errorResult("http_error", fmt.Sprintf("HTTP %d (%s)", httpErr.StatusCode, httpErr.Status), details)
	}

	var gqlErr *client.GraphQLError
	if errors.As(err, &gqlErr) {
		details := map[string]any{
			"errors": gqlErr.Errors,
		}
		if len(bytes.TrimSpace(gqlErr.Data)) > 0 && !bytes.Equal(bytes.TrimSpace(gqlErr.Data), []byte("null")) {
			dataBytes := gqlErr.Data
			if len(dataBytes) > maxBytes {
				details["partial_data"] = string(truncateUTF8(dataBytes, maxBytes))
				details["truncated"] = true
			} else {
				details["partial_data"] = json.RawMessage(dataBytes)
			}
		}
		return errorResult("graphql_error", gqlErr.Error(), details)
	}

	return errorResult("request_error", err.Error(), nil)
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

func errorResult(kind, message string, details map[string]any) *mcp.CallToolResult {
	payload := map[string]any{
		"error":   kind,
		"message": message,
	}
	for k, v := range details {
		payload[k] = v
	}
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		encoded = []byte(fmt.Sprintf(`{"error":%q,"message":%q}`, kind, message))
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
	}
}

func truncateUTF8(b []byte, maxBytes int) []byte {
	if len(b) <= maxBytes {
		return b
	}
	b = b[:maxBytes]
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return b
}
