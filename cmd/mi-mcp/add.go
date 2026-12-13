package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/NicholasRaynes/mi-mcp/internal/config"
	"gopkg.in/yaml.v3"
)

func runAddCmd(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(out)
	cfgPath := fs.String("config", defaultConfigPath, "path to mi-mcp YAML config")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return runAdd(*cfgPath, in, out)
}

func runAdd(cfgPath string, in io.Reader, out io.Writer) error {
	var cfg *config.Config
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("read %q: %w", cfgPath, err)
		}
		cfg = &config.Config{}
	} else {
		cfg, err = config.ParseBytes(data)
		if err != nil {
			return fmt.Errorf("parse existing %q: %w", cfgPath, err)
		}
	}

	p := &prompter{
		scanner: bufio.NewScanner(in),
		out:     out,
	}

	api, err := promptAPI(p, cfg.APIs)
	if err != nil {
		return err
	}
	cfg.APIs = append(cfg.APIs, api)

	// Validate structural correctness on a copy so ${ENV_VAR} placeholders aren't overwritten.
	checkCfg := cloneConfig(cfg)
	config.ApplyDefaults(checkCfg)
	if err := config.Validate(checkCfg); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	encoded, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encode YAML: %w", err)
	}

	if err := ensureParentDir(cfgPath); err != nil {
		return err
	}
	if err := os.WriteFile(cfgPath, encoded, 0o600); err != nil {
		return fmt.Errorf("write %q: %w", cfgPath, err)
	}

	_, _ = fmt.Fprintf(out, "Added API %q to %s. Run `mi-mcp validate --config %s` once environment variables are set.\n", api.Name, cfgPath, cfgPath)
	return nil
}

func promptAPI(p *prompter, existing []config.APIConfig) (config.APIConfig, error) {
	var api config.APIConfig

	for {
		name, err := p.askRequired("API name (letters, digits, _, -)")
		if err != nil {
			return api, err
		}
		dup := false
		for _, ex := range existing {
			if ex.Name == name {
				dup = true
				break
			}
		}
		if dup {
			_, _ = fmt.Fprintf(p.out, "API %q already exists.\n", name)
			continue
		}
		api.Name = name
		break
	}

	apiType, err := p.askChoice("API type", []string{"rest", "graphql"}, "rest")
	if err != nil {
		return api, err
	}
	api.Type = apiType

	api.BaseURL, err = p.askRequired("Base URL (e.g. https://api.example.com)")
	if err != nil {
		return api, err
	}

	authCfg, err := promptAuth(p)
	if err != nil {
		return api, err
	}
	api.Auth = authCfg

	switch api.Type {
	case "rest":
		tool, err := promptRESTTool(p)
		if err != nil {
			return api, err
		}
		api.Tools = []config.RESTTool{tool}
	case "graphql":
		op, err := promptGraphQLOp(p)
		if err != nil {
			return api, err
		}
		api.Operations = []config.GraphQLOperation{op}
	}

	return api, nil
}

func promptAuth(p *prompter) (config.AuthConfig, error) {
	var authCfg config.AuthConfig
	t, err := p.askChoice("Auth type", []string{"none", "api_key", "bearer", "basic", "oauth2"}, "none")
	if err != nil {
		return authCfg, err
	}
	authCfg.Type = t

	switch t {
	case "none":
	case "api_key":
		authCfg.In, err = p.askChoice("API key location", []string{"header", "query"}, "header")
		if err != nil {
			return authCfg, err
		}
		authCfg.Name, err = p.askRequired("API key parameter/header name (e.g. X-API-Key)")
		if err != nil {
			return authCfg, err
		}
		authCfg.Value, err = p.askRequired("API key value (e.g. ${MY_API_KEY})")
		if err != nil {
			return authCfg, err
		}
	case "bearer":
		authCfg.Token, err = p.askRequired("Bearer token (e.g. ${MY_API_TOKEN})")
		if err != nil {
			return authCfg, err
		}
	case "basic":
		authCfg.Username, err = p.askRequired("Basic auth username (e.g. ${API_USER})")
		if err != nil {
			return authCfg, err
		}
		authCfg.Password, err = p.askRequired("Basic auth password (e.g. ${API_PASS})")
		if err != nil {
			return authCfg, err
		}
	case "oauth2":
		authCfg.TokenURL, err = p.askRequired("OAuth2 token URL")
		if err != nil {
			return authCfg, err
		}
		authCfg.ClientID, err = p.askRequired("OAuth2 client ID (e.g. ${OAUTH_CLIENT_ID})")
		if err != nil {
			return authCfg, err
		}
		authCfg.ClientSecret, err = p.askRequired("OAuth2 client secret (e.g. ${OAUTH_CLIENT_SECRET})")
		if err != nil {
			return authCfg, err
		}
		scopesRaw, err := p.askDefault("OAuth2 scopes (comma-separated, optional)", "")
		if err != nil {
			return authCfg, err
		}
		if scopesRaw != "" {
			for _, s := range strings.Split(scopesRaw, ",") {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					authCfg.Scopes = append(authCfg.Scopes, trimmed)
				}
			}
		}
	}
	return authCfg, nil
}

func promptRESTTool(p *prompter) (config.RESTTool, error) {
	var tool config.RESTTool
	var err error

	tool.Name, err = p.askRequired("Tool name (e.g. get_user)")
	if err != nil {
		return tool, err
	}
	tool.Description, err = p.askDefault("Tool description", "")
	if err != nil {
		return tool, err
	}
	tool.Method, err = p.askChoice("HTTP method", []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}, "GET")
	if err != nil {
		return tool, err
	}
	tool.Method = strings.ToUpper(tool.Method)
	tool.Path, err = p.askRequired("Endpoint path (must start with /, e.g. /users/{id})")
	if err != nil {
		return tool, err
	}
	if tool.Method != "GET" && tool.Method != "HEAD" {
		tool.BodyType, err = p.askChoice("Body encoding", []string{"json", "form"}, "json")
		if err != nil {
			return tool, err
		}
	}

	for {
		addMore, err := p.askBool("Add a parameter?", false)
		if err != nil {
			return tool, err
		}
		if !addMore {
			break
		}
		param, err := promptParam(p, true, tool.Method)
		if err != nil {
			return tool, err
		}
		tool.Params = append(tool.Params, param)
	}
	return tool, nil
}

func promptGraphQLOp(p *prompter) (config.GraphQLOperation, error) {
	var op config.GraphQLOperation
	var err error

	op.Name, err = p.askRequired("Operation name (e.g. get_user)")
	if err != nil {
		return op, err
	}
	op.Description, err = p.askDefault("Operation description", "")
	if err != nil {
		return op, err
	}
	op.Type, err = p.askChoice("Operation type", []string{"query", "mutation"}, "query")
	if err != nil {
		return op, err
	}
	op.Query, err = p.askRequired("GraphQL query/mutation string")
	if err != nil {
		return op, err
	}

	for {
		addMore, err := p.askBool("Add a variable?", false)
		if err != nil {
			return op, err
		}
		if !addMore {
			break
		}
		param, err := promptParam(p, false, "")
		if err != nil {
			return op, err
		}
		op.Variables = append(op.Variables, param)
	}
	return op, nil
}

func promptParam(p *prompter, isREST bool, method string) (config.Param, error) {
	var param config.Param
	var err error

	param.Name, err = p.askRequired("Parameter name")
	if err != nil {
		return param, err
	}
	if isREST {
		locs := []string{"path", "query", "header", "body"}
		if method == "GET" || method == "HEAD" {
			locs = []string{"path", "query", "header"}
		}
		param.In, err = p.askChoice("Parameter location", locs, "query")
		if err != nil {
			return param, err
		}
	}
	param.Type, err = p.askChoice("Parameter type", []string{"string", "integer", "number", "boolean", "array", "object"}, "string")
	if err != nil {
		return param, err
	}
	param.Description, err = p.askDefault("Parameter description", "")
	if err != nil {
		return param, err
	}
	if param.In == "path" {
		param.Required = true
	} else {
		param.Required, err = p.askBool("Required?", false)
		if err != nil {
			return param, err
		}
	}
	return param, nil
}

type prompter struct {
	scanner *bufio.Scanner
	out     io.Writer
}

func (p *prompter) readLine(label string) (string, error) {
	_, _ = fmt.Fprintf(p.out, "%s: ", label)
	if !p.scanner.Scan() {
		if err := p.scanner.Err(); err != nil {
			return "", err
		}
		return "", errors.New("unexpected end of input")
	}
	return strings.TrimSpace(p.scanner.Text()), nil
}

func (p *prompter) askRequired(label string) (string, error) {
	for {
		val, err := p.readLine(label)
		if err != nil {
			return "", err
		}
		if val != "" {
			return val, nil
		}
		_, _ = fmt.Fprintln(p.out, "Value is required.")
	}
}

func (p *prompter) askDefault(label, def string) (string, error) {
	prompt := label
	if def != "" {
		prompt = fmt.Sprintf("%s [%s]", label, def)
	}
	val, err := p.readLine(prompt)
	if err != nil {
		return "", err
	}
	if val == "" {
		return def, nil
	}
	return val, nil
}

func (p *prompter) askChoice(label string, choices []string, def string) (string, error) {
	prompt := fmt.Sprintf("%s (%s) [%s]", label, strings.Join(choices, "/"), def)
	for {
		val, err := p.readLine(prompt)
		if err != nil {
			return "", err
		}
		if val == "" {
			return def, nil
		}
		lower := strings.ToLower(val)
		for _, c := range choices {
			if strings.ToLower(c) == lower {
				return c, nil
			}
		}
		_, _ = fmt.Fprintf(p.out, "Please choose one of: %s\n", strings.Join(choices, ", "))
	}
}

func (p *prompter) askBool(label string, def bool) (bool, error) {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	for {
		val, err := p.readLine(fmt.Sprintf("%s (%s)", label, hint))
		if err != nil {
			return false, err
		}
		if val == "" {
			return def, nil
		}
		switch strings.ToLower(val) {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		default:
			_, _ = fmt.Fprintln(p.out, "Please answer y or n.")
		}
	}
}

func cloneConfig(cfg *config.Config) *config.Config {
	data, _ := yaml.Marshal(cfg)
	out, _ := config.ParseBytes(data)
	if out == nil {
		return &config.Config{}
	}
	return out
}
