package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	DefaultServerName       = "mi-mcp"
	DefaultServerVersion    = "0.1.0"
	DefaultTransport        = "stdio"
	DefaultHTTPListen       = "127.0.0.1:8080"
	DefaultHTTPPath         = "/mcp"
	DefaultMaxResponseBytes = 32 * 1024
	DefaultTimeout          = 30 * time.Second
)

var validNameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

type Config struct {
	Server ServerConfig `yaml:"server,omitempty"`
	APIs   []APIConfig  `yaml:"apis"`
}

type ServerConfig struct {
	Name             string     `yaml:"name,omitempty"`
	Version          string     `yaml:"version,omitempty"`
	Transport        string     `yaml:"transport,omitempty"`
	HTTP             HTTPConfig `yaml:"http,omitempty"`
	MaxResponseBytes int        `yaml:"max_response_bytes,omitempty"`
}

type HTTPConfig struct {
	Listen string `yaml:"listen,omitempty"`
	Path   string `yaml:"path,omitempty"`
}

type APIConfig struct {
	Name       string             `yaml:"name"`
	Type       string             `yaml:"type"` // rest | graphql
	BaseURL    string             `yaml:"base_url"`
	Timeout    time.Duration      `yaml:"timeout,omitempty"`
	Headers    map[string]string  `yaml:"headers,omitempty"`
	Auth       AuthConfig         `yaml:"auth,omitempty"`
	Tools      []RESTTool         `yaml:"tools,omitempty"`
	Operations []GraphQLOperation `yaml:"operations,omitempty"`
}

type AuthConfig struct {
	Type         string   `yaml:"type,omitempty"` // none | api_key | bearer | basic | oauth2
	In           string   `yaml:"in,omitempty"`   // api_key: header | query
	Name         string   `yaml:"name,omitempty"` // api_key: header/query key name
	Value        string   `yaml:"value,omitempty"`
	Token        string   `yaml:"token,omitempty"`
	Username     string   `yaml:"username,omitempty"`
	Password     string   `yaml:"password,omitempty"`
	TokenURL     string   `yaml:"token_url,omitempty"`
	ClientID     string   `yaml:"client_id,omitempty"`
	ClientSecret string   `yaml:"client_secret,omitempty"`
	Scopes       []string `yaml:"scopes,omitempty"`
}

type RESTTool struct {
	Name        string            `yaml:"name"`
	Description string            `yaml:"description,omitempty"`
	Method      string            `yaml:"method"`
	Path        string            `yaml:"path"`
	Headers     map[string]string `yaml:"headers,omitempty"`
	BodyType    string            `yaml:"body_type,omitempty"` // json | form
	Params      []Param           `yaml:"params,omitempty"`
}

type GraphQLOperation struct {
	Name        string            `yaml:"name"`
	Description string            `yaml:"description,omitempty"`
	Type        string            `yaml:"type,omitempty"` // query | mutation
	Query       string            `yaml:"query"`
	Headers     map[string]string `yaml:"headers,omitempty"`
	Variables   []Param           `yaml:"variables,omitempty"`
}

type Param struct {
	Name        string `yaml:"name"`
	In          string `yaml:"in,omitempty"` // REST only: path | query | header | body
	Type        string `yaml:"type"`         // string | integer | number | boolean | array | object
	Description string `yaml:"description,omitempty"`
	Required    bool   `yaml:"required,omitempty"`
	Default     any    `yaml:"default,omitempty"`
	Enum        []any  `yaml:"enum,omitempty"`
	ItemsType   string `yaml:"items_type,omitempty"`
}

// Load reads a YAML configuration file, expands ${ENV_VAR} references, applies defaults, and validates it.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	return LoadBytes(data)
}

// LoadBytes parses YAML bytes, expands ${ENV_VAR} references, applies defaults, and validates the config.
func LoadBytes(data []byte) (*Config, error) {
	return loadBytesWithLookup(data, os.LookupEnv)
}

func loadBytesWithLookup(data []byte, lookup func(string) (string, bool)) (*Config, error) {
	cfg, err := ParseBytes(data)
	if err != nil {
		return nil, err
	}
	if err := ExpandEnv(cfg, lookup); err != nil {
		return nil, err
	}
	ApplyDefaults(cfg)
	if err := Validate(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ParseBytes decodes YAML strictly without expanding environment variables.
func ParseBytes(data []byte) (*Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("config file is empty")
	}

	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse YAML: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("parse YAML: multiple YAML documents are not supported")
	}
	return &cfg, nil
}

// ApplyDefaults populates omitted optional configuration fields with standard defaults.
func ApplyDefaults(cfg *Config) {
	if cfg.Server.Name == "" {
		cfg.Server.Name = DefaultServerName
	}
	if cfg.Server.Version == "" {
		cfg.Server.Version = DefaultServerVersion
	}
	if cfg.Server.Transport == "" {
		cfg.Server.Transport = DefaultTransport
	}
	if cfg.Server.HTTP.Listen == "" {
		cfg.Server.HTTP.Listen = DefaultHTTPListen
	}
	if cfg.Server.HTTP.Path == "" {
		cfg.Server.HTTP.Path = DefaultHTTPPath
	} else if !strings.HasPrefix(cfg.Server.HTTP.Path, "/") {
		cfg.Server.HTTP.Path = "/" + cfg.Server.HTTP.Path
	}
	if cfg.Server.MaxResponseBytes == 0 {
		cfg.Server.MaxResponseBytes = DefaultMaxResponseBytes
	}

	for i := range cfg.APIs {
		api := &cfg.APIs[i]
		api.Type = strings.ToLower(strings.TrimSpace(api.Type))
		if api.Timeout == 0 {
			api.Timeout = DefaultTimeout
		}
		if api.Auth.Type == "" {
			api.Auth.Type = "none"
		} else {
			api.Auth.Type = strings.ToLower(strings.TrimSpace(api.Auth.Type))
		}
		api.Auth.In = strings.ToLower(strings.TrimSpace(api.Auth.In))

		for j := range api.Tools {
			tool := &api.Tools[j]
			tool.Method = strings.ToUpper(strings.TrimSpace(tool.Method))
			if tool.BodyType == "" {
				tool.BodyType = "json"
			} else {
				tool.BodyType = strings.ToLower(strings.TrimSpace(tool.BodyType))
			}
			for k := range tool.Params {
				tool.Params[k].In = strings.ToLower(strings.TrimSpace(tool.Params[k].In))
				tool.Params[k].Type = strings.ToLower(strings.TrimSpace(tool.Params[k].Type))
				tool.Params[k].ItemsType = strings.ToLower(strings.TrimSpace(tool.Params[k].ItemsType))
				if tool.Params[k].In == "path" {
					tool.Params[k].Required = true
				}
			}
		}

		for j := range api.Operations {
			op := &api.Operations[j]
			if op.Type == "" {
				op.Type = "query"
			} else {
				op.Type = strings.ToLower(strings.TrimSpace(op.Type))
			}
			for k := range op.Variables {
				op.Variables[k].Type = strings.ToLower(strings.TrimSpace(op.Variables[k].Type))
				op.Variables[k].ItemsType = strings.ToLower(strings.TrimSpace(op.Variables[k].ItemsType))
			}
		}
	}
}

// ExpandEnv expands ${ENV_VAR} placeholders in string fields across cfg.
func ExpandEnv(cfg *Config, lookup func(string) (string, bool)) error {
	if lookup == nil {
		lookup = os.LookupEnv
	}

	expand := func(field, val string) (string, error) {
		return expandString(field, val, lookup)
	}

	var err error
	if cfg.Server.Name, err = expand("server.name", cfg.Server.Name); err != nil {
		return err
	}
	if cfg.Server.Version, err = expand("server.version", cfg.Server.Version); err != nil {
		return err
	}
	if cfg.Server.Transport, err = expand("server.transport", cfg.Server.Transport); err != nil {
		return err
	}
	if cfg.Server.HTTP.Listen, err = expand("server.http.listen", cfg.Server.HTTP.Listen); err != nil {
		return err
	}
	if cfg.Server.HTTP.Path, err = expand("server.http.path", cfg.Server.HTTP.Path); err != nil {
		return err
	}

	for i := range cfg.APIs {
		api := &cfg.APIs[i]
		prefix := fmt.Sprintf("apis[%d]", i)

		if api.Name, err = expand(prefix+".name", api.Name); err != nil {
			return err
		}
		if api.Type, err = expand(prefix+".type", api.Type); err != nil {
			return err
		}
		if api.BaseURL, err = expand(prefix+".base_url", api.BaseURL); err != nil {
			return err
		}
		if err = expandMap(prefix+".headers", api.Headers, lookup); err != nil {
			return err
		}
		if err = expandAuth(prefix+".auth", &api.Auth, lookup); err != nil {
			return err
		}

		for j := range api.Tools {
			t := &api.Tools[j]
			tPrefix := fmt.Sprintf("%s.tools[%d]", prefix, j)
			if t.Path, err = expand(tPrefix+".path", t.Path); err != nil {
				return err
			}
			if err = expandMap(tPrefix+".headers", t.Headers, lookup); err != nil {
				return err
			}
			if err = expandParamDefaults(tPrefix+".params", t.Params, lookup); err != nil {
				return err
			}
		}

		for j := range api.Operations {
			op := &api.Operations[j]
			opPrefix := fmt.Sprintf("%s.operations[%d]", prefix, j)
			if err = expandMap(opPrefix+".headers", op.Headers, lookup); err != nil {
				return err
			}
			if err = expandParamDefaults(opPrefix+".variables", op.Variables, lookup); err != nil {
				return err
			}
		}
	}

	return nil
}

func expandParamDefaults(prefix string, params []Param, lookup func(string) (string, bool)) error {
	for k := range params {
		if s, ok := params[k].Default.(string); ok {
			expanded, err := expandString(fmt.Sprintf("%s[%d].default", prefix, k), s, lookup)
			if err != nil {
				return err
			}
			params[k].Default = expanded
		}
	}
	return nil
}

func expandAuth(prefix string, auth *AuthConfig, lookup func(string) (string, bool)) error {
	fields := []struct {
		suffix string
		target *string
	}{
		{".type", &auth.Type},
		{".in", &auth.In},
		{".name", &auth.Name},
		{".value", &auth.Value},
		{".token", &auth.Token},
		{".username", &auth.Username},
		{".password", &auth.Password},
		{".token_url", &auth.TokenURL},
		{".client_id", &auth.ClientID},
		{".client_secret", &auth.ClientSecret},
	}
	for _, f := range fields {
		expanded, err := expandString(prefix+f.suffix, *f.target, lookup)
		if err != nil {
			return err
		}
		*f.target = expanded
	}
	for i := range auth.Scopes {
		expanded, err := expandString(fmt.Sprintf("%s.scopes[%d]", prefix, i), auth.Scopes[i], lookup)
		if err != nil {
			return err
		}
		auth.Scopes[i] = expanded
	}
	return nil
}

func expandMap(prefix string, m map[string]string, lookup func(string) (string, bool)) error {
	for k, v := range m {
		expanded, err := expandString(fmt.Sprintf("%s[%q]", prefix, k), v, lookup)
		if err != nil {
			return err
		}
		m[k] = expanded
	}
	return nil
}

func expandString(field, val string, lookup func(string) (string, bool)) (string, error) {
	if !strings.Contains(val, "${") {
		return val, nil
	}

	var b strings.Builder
	i := 0
	for i < len(val) {
		idx := strings.Index(val[i:], "${")
		if idx < 0 {
			b.WriteString(val[i:])
			break
		}
		b.WriteString(val[i : i+idx])
		start := i + idx + 2
		end := strings.IndexByte(val[start:], '}')
		if end < 0 {
			return "", fmt.Errorf("%s: unclosed environment variable placeholder", field)
		}
		name := val[start : start+end]
		if !isValidEnvName(name) {
			return "", fmt.Errorf("%s: invalid environment variable name %q", field, name)
		}
		envVal, ok := lookup(name)
		if !ok {
			return "", fmt.Errorf("%s: required environment variable %q is not set", field, name)
		}
		b.WriteString(envVal)
		i = start + end + 1
	}
	return b.String(), nil
}

func isValidEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

// Validate checks that cfg satisfies all structural, transport, auth, and tool rules.
func Validate(cfg *Config) error {
	if cfg.Server.Transport != "stdio" && cfg.Server.Transport != "streamable-http" {
		return fmt.Errorf("server.transport: must be \"stdio\" or \"streamable-http\", got %q", cfg.Server.Transport)
	}
	if _, _, err := net.SplitHostPort(cfg.Server.HTTP.Listen); err != nil {
		return fmt.Errorf("server.http.listen: invalid host:port %q: %w", cfg.Server.HTTP.Listen, err)
	}
	if cfg.Server.MaxResponseBytes <= 0 {
		return fmt.Errorf("server.max_response_bytes: must be positive, got %d", cfg.Server.MaxResponseBytes)
	}

	if len(cfg.APIs) == 0 {
		return errors.New("apis: at least one API must be configured")
	}

	seenAPIs := make(map[string]struct{}, len(cfg.APIs))
	seenMCPTools := make(map[string]struct{})

	for i, api := range cfg.APIs {
		prefix := fmt.Sprintf("apis[%d]", i)
		if api.Name == "" {
			return fmt.Errorf("%s.name: is required", prefix)
		}
		if !validNameRe.MatchString(api.Name) {
			return fmt.Errorf("%s.name: %q must contain only letters, digits, '_' or '-'", prefix, api.Name)
		}
		if _, dup := seenAPIs[api.Name]; dup {
			return fmt.Errorf("%s.name: duplicate API name %q", prefix, api.Name)
		}
		seenAPIs[api.Name] = struct{}{}

		if err := validateHTTPURL(prefix+".base_url", api.BaseURL); err != nil {
			return err
		}
		if api.Timeout <= 0 {
			return fmt.Errorf("%s.timeout: must be positive", prefix)
		}
		if err := validateAuth(prefix+".auth", api.Auth); err != nil {
			return err
		}

		switch api.Type {
		case "rest":
			if len(api.Operations) > 0 {
				return fmt.Errorf("%s: rest API %q must define tools, not operations", prefix, api.Name)
			}
			if len(api.Tools) == 0 {
				return fmt.Errorf("%s.tools: rest API %q must define at least one tool", prefix, api.Name)
			}
			seenTools := make(map[string]struct{}, len(api.Tools))
			for j, tool := range api.Tools {
				tPrefix := fmt.Sprintf("%s.tools[%d]", prefix, j)
				if err := validateToolName(tPrefix, api.Name, tool.Name, seenTools, seenMCPTools); err != nil {
					return err
				}
				if err := validateRESTTool(tPrefix, tool); err != nil {
					return err
				}
			}
		case "graphql":
			if len(api.Tools) > 0 {
				return fmt.Errorf("%s: graphql API %q must define operations, not tools", prefix, api.Name)
			}
			if len(api.Operations) == 0 {
				return fmt.Errorf("%s.operations: graphql API %q must define at least one operation", prefix, api.Name)
			}
			seenOps := make(map[string]struct{}, len(api.Operations))
			for j, op := range api.Operations {
				opPrefix := fmt.Sprintf("%s.operations[%d]", prefix, j)
				if err := validateToolName(opPrefix, api.Name, op.Name, seenOps, seenMCPTools); err != nil {
					return err
				}
				if err := validateGraphQLOperation(opPrefix, op); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("%s.type: must be \"rest\" or \"graphql\", got %q", prefix, api.Type)
		}
	}

	return nil
}

func validateToolName(prefix, apiName, toolName string, seenInAPI, seenMCP map[string]struct{}) error {
	if toolName == "" {
		return fmt.Errorf("%s.name: is required", prefix)
	}
	if !validNameRe.MatchString(toolName) {
		return fmt.Errorf("%s.name: %q must contain only letters, digits, '_' or '-'", prefix, toolName)
	}
	if _, dup := seenInAPI[toolName]; dup {
		return fmt.Errorf("%s.name: duplicate tool name %q in API %q", prefix, toolName, apiName)
	}
	seenInAPI[toolName] = struct{}{}

	full := apiName + "_" + toolName
	if _, dup := seenMCP[full]; dup {
		return fmt.Errorf("%s.name: resulting MCP tool name %q collides with another tool", prefix, full)
	}
	seenMCP[full] = struct{}{}
	return nil
}

func validateAuth(prefix string, auth AuthConfig) error {
	switch auth.Type {
	case "none":
		return nil
	case "api_key":
		if auth.In != "header" && auth.In != "query" {
			return fmt.Errorf("%s.in: must be \"header\" or \"query\", got %q", prefix, auth.In)
		}
		if auth.Name == "" {
			return fmt.Errorf("%s.name: is required for api_key auth", prefix)
		}
		if auth.Value == "" {
			return fmt.Errorf("%s.value: is required for api_key auth", prefix)
		}
		return nil
	case "bearer":
		if auth.Token == "" {
			return fmt.Errorf("%s.token: is required for bearer auth", prefix)
		}
		return nil
	case "basic":
		if auth.Username == "" {
			return fmt.Errorf("%s.username: is required for basic auth", prefix)
		}
		if auth.Password == "" {
			return fmt.Errorf("%s.password: is required for basic auth", prefix)
		}
		return nil
	case "oauth2":
		if err := validateHTTPURL(prefix+".token_url", auth.TokenURL); err != nil {
			return err
		}
		if auth.ClientID == "" {
			return fmt.Errorf("%s.client_id: is required for oauth2 auth", prefix)
		}
		if auth.ClientSecret == "" {
			return fmt.Errorf("%s.client_secret: is required for oauth2 auth", prefix)
		}
		return nil
	default:
		return fmt.Errorf("%s.type: unsupported auth type %q", prefix, auth.Type)
	}
}

func validateRESTTool(prefix string, tool RESTTool) error {
	switch tool.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
	default:
		return fmt.Errorf("%s.method: unsupported HTTP method %q", prefix, tool.Method)
	}
	if tool.Path == "" || !strings.HasPrefix(tool.Path, "/") {
		return fmt.Errorf("%s.path: must start with '/'", prefix)
	}
	if tool.BodyType != "json" && tool.BodyType != "form" {
		return fmt.Errorf("%s.body_type: must be \"json\" or \"form\", got %q", prefix, tool.BodyType)
	}

	pathPlaceholders, err := extractPathPlaceholders(tool.Path)
	if err != nil {
		return fmt.Errorf("%s.path: %w", prefix, err)
	}

	seenParams := make(map[string]struct{}, len(tool.Params))
	declaredPathParams := make(map[string]struct{})

	for k, p := range tool.Params {
		pPrefix := fmt.Sprintf("%s.params[%d]", prefix, k)
		if err := validateParamBase(pPrefix, p, seenParams); err != nil {
			return err
		}
		switch p.In {
		case "path":
			if _, ok := pathPlaceholders[p.Name]; !ok {
				return fmt.Errorf("%s: path parameter %q is not present in path %q", pPrefix, p.Name, tool.Path)
			}
			declaredPathParams[p.Name] = struct{}{}
		case "query", "header":
		case "body":
			if tool.Method == "GET" || tool.Method == "HEAD" {
				return fmt.Errorf("%s: body parameter %q is not allowed on %s requests", pPrefix, p.Name, tool.Method)
			}
		default:
			return fmt.Errorf("%s.in: must be path, query, header, or body, got %q", pPrefix, p.In)
		}
	}

	for name := range pathPlaceholders {
		if _, ok := declaredPathParams[name]; !ok {
			return fmt.Errorf("%s.path: placeholder {%s} has no matching param with in: path", prefix, name)
		}
	}
	return nil
}

func validateGraphQLOperation(prefix string, op GraphQLOperation) error {
	if op.Type != "query" && op.Type != "mutation" {
		return fmt.Errorf("%s.type: must be \"query\" or \"mutation\", got %q", prefix, op.Type)
	}
	if strings.TrimSpace(op.Query) == "" {
		return fmt.Errorf("%s.query: is required", prefix)
	}
	seenVars := make(map[string]struct{}, len(op.Variables))
	for k, v := range op.Variables {
		vPrefix := fmt.Sprintf("%s.variables[%d]", prefix, k)
		if v.In != "" {
			return fmt.Errorf("%s.in: not valid on GraphQL variables", vPrefix)
		}
		if err := validateParamBase(vPrefix, v, seenVars); err != nil {
			return err
		}
	}
	return nil
}

func validateParamBase(prefix string, p Param, seen map[string]struct{}) error {
	if p.Name == "" {
		return fmt.Errorf("%s.name: is required", prefix)
	}
	if _, dup := seen[p.Name]; dup {
		return fmt.Errorf("%s.name: duplicate parameter %q", prefix, p.Name)
	}
	seen[p.Name] = struct{}{}

	if !isValidSchemaType(p.Type) {
		return fmt.Errorf("%s.type: unsupported type %q", prefix, p.Type)
	}
	if p.ItemsType != "" {
		if p.Type != "array" {
			return fmt.Errorf("%s.items_type: only valid when type is \"array\"", prefix)
		}
		if !isValidSchemaType(p.ItemsType) {
			return fmt.Errorf("%s.items_type: unsupported type %q", prefix, p.ItemsType)
		}
	}
	return nil
}

func isValidSchemaType(t string) bool {
	switch t {
	case "string", "integer", "number", "boolean", "array", "object":
		return true
	default:
		return false
	}
}

func extractPathPlaceholders(path string) (map[string]struct{}, error) {
	placeholders := make(map[string]struct{})
	i := 0
	for i < len(path) {
		open := strings.IndexByte(path[i:], '{')
		if open < 0 {
			break
		}
		start := i + open + 1
		closeIdx := strings.IndexByte(path[start:], '}')
		if closeIdx < 0 {
			return nil, errors.New("unclosed '{' in path")
		}
		name := path[start : start+closeIdx]
		if name == "" {
			return nil, errors.New("empty '{}' placeholder in path")
		}
		placeholders[name] = struct{}{}
		i = start + closeIdx + 1
	}
	return placeholders, nil
}

func validateHTTPURL(field, raw string) error {
	if raw == "" {
		return fmt.Errorf("%s: is required", field)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s: invalid URL %q: %w", field, raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%s: scheme must be http or https, got %q", field, u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("%s: host is required", field)
	}
	return nil
}
