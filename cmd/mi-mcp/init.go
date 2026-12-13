package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const starterConfigYAML = `server:
  name: mi-mcp
  version: 0.1.0
  transport: stdio
  http:
    listen: 127.0.0.1:8080
    path: /mcp
  max_response_bytes: 32768

apis:
  - name: example
    type: rest
    base_url: https://api.example.com/v1
    timeout: 30s
    auth:
      type: bearer
      token: ${EXAMPLE_API_TOKEN}
    tools:
      - name: get_item
        description: Fetch an item by ID
        method: GET
        path: /items/{id}
        params:
          - name: id
            in: path
            type: string
            description: Item identifier
            required: true
`

const starterEnvExample = `# Environment variables referenced in mi-mcp.yaml
EXAMPLE_API_TOKEN=replace-with-your-token
`

func runInitCmd(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(out)
	cfgPath := fs.String("config", defaultConfigPath, "path for generated mi-mcp YAML config")
	force := fs.Bool("force", false, "overwrite existing files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return runInit(*cfgPath, *force, out)
}

func runInit(cfgPath string, force bool, out io.Writer) error {
	if err := ensureParentDir(cfgPath); err != nil {
		return err
	}

	envPath := filepath.Join(filepath.Dir(cfgPath), ".env.example")

	if err := writeIfAllowed(cfgPath, []byte(starterConfigYAML), force, out); err != nil {
		return err
	}
	return writeIfAllowed(envPath, []byte(starterEnvExample), force, out)
}

func ensureParentDir(path string) error {
	dir := filepath.Dir(path)
	if dir == "" || dir == "." {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %q: %w", dir, err)
	}
	return nil
}

func writeIfAllowed(path string, content []byte, force bool, out io.Writer) error {
	if !force {
		if _, err := os.Stat(path); err == nil {
			_, _ = fmt.Fprintf(out, "exists, skipping %s (use --force to overwrite)\n", path)
			return nil
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("check %q: %w", path, err)
		}
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	_, _ = fmt.Fprintf(out, "created %s\n", path)
	return nil
}
