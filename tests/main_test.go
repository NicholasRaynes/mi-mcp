package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var cliBin string

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "mi-mcp-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp dir: %v\n", err)
		os.Exit(1)
	}

	exeName := "mi-mcp"
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	cliBin = filepath.Join(tmpDir, exeName)

	build := exec.Command("go", "build", "-o", cliBin, "../cmd/mi-mcp")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build mi-mcp: %v\n%s\n", err, out)
		_ = os.RemoveAll(tmpDir)
		os.Exit(1)
	}

	code := m.Run()
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

func runCLI(t *testing.T, stdin string, env []string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(cliBin, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func TestInitAndValidate(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mi-mcp.yaml")
	envPath := filepath.Join(dir, ".env.example")

	stdout, stderr, err := runCLI(t, "", nil, "init", "--config", cfgPath)
	if err != nil {
		t.Fatalf("init failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("mi-mcp.yaml not created: %v", err)
	}
	if _, err := os.Stat(envPath); err != nil {
		t.Fatalf(".env.example not created: %v", err)
	}

	// Validate fails before env var is set.
	_, stderr, err = runCLI(t, "", nil, "validate", "--config", cfgPath)
	if err == nil || !strings.Contains(stderr, "EXAMPLE_API_TOKEN") {
		t.Fatalf("expected missing EXAMPLE_API_TOKEN error, got err=%v stderr=%q", err, stderr)
	}

	// Validate passes once env var is set.
	stdout, stderr, err = runCLI(t, "", []string{"EXAMPLE_API_TOKEN=test-token"}, "validate", "--config", cfgPath)
	if err != nil {
		t.Fatalf("validate failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "Config valid") {
		t.Errorf("unexpected validate output: %s", stdout)
	}

	// Second init without --force skips existing files.
	if err := os.WriteFile(cfgPath, []byte("custom-marker"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	stdout, stderr, err = runCLI(t, "", nil, "init", "--config", cfgPath)
	if err != nil {
		t.Fatalf("second init failed: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "skipping") {
		t.Errorf("expected skip message, got: %s", stdout)
	}
	if got, _ := os.ReadFile(cfgPath); string(got) != "custom-marker" {
		t.Errorf("init without --force overwrote existing config")
	}

	// Init with --force overwrites existing files.
	_, stderr, err = runCLI(t, "", nil, "init", "--config", cfgPath, "--force")
	if err != nil {
		t.Fatalf("init --force failed: %v\nstderr: %s", err, stderr)
	}
	if got, _ := os.ReadFile(cfgPath); !strings.Contains(string(got), "EXAMPLE_API_TOKEN") {
		t.Errorf("init --force did not restore starter config")
	}
}

func TestAddRESTAndGraphQL(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mi-mcp.yaml")

	restInput := strings.Join([]string{
		"github",
		"rest",
		"https://api.github.com",
		"bearer",
		"${GITHUB_TOKEN}",
		"get_repo",
		"Fetch repository metadata",
		"GET",
		"/repos/{owner}/{repo}",
		"y",
		"owner",
		"path",
		"string",
		"Repository owner",
		"y",
		"repo",
		"path",
		"string",
		"Repository name",
		"n",
	}, "\n") + "\n"

	if _, stderr, err := runCLI(t, restInput, nil, "add", "--config", cfgPath); err != nil {
		t.Fatalf("add REST failed: %v\nstderr: %s", err, stderr)
	}

	gqlInput := strings.Join([]string{
		"countries",
		"graphql",
		"https://countries.trevorblades.com/graphql",
		"none",
		"country",
		"Fetch country details by ISO code",
		"query",
		`query($code: ID!) { country(code: $code) { name } }`,
		"y",
		"code",
		"string",
		"ISO country code",
		"y",
		"n",
	}, "\n") + "\n"

	if _, stderr, err := runCLI(t, gqlInput, nil, "add", "--config", cfgPath); err != nil {
		t.Fatalf("add GraphQL failed: %v\nstderr: %s", err, stderr)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !strings.Contains(string(raw), "${GITHUB_TOKEN}") {
		t.Fatalf("expected ${GITHUB_TOKEN} placeholder preserved in:\n%s", string(raw))
	}

	stdout, stderr, err := runCLI(t, "", []string{"GITHUB_TOKEN=ghp_test"}, "validate", "--config", cfgPath)
	if err != nil {
		t.Fatalf("validate after add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "2 API(s), 2 tool(s)") {
		t.Errorf("unexpected validate output: %s", stdout)
	}
}

func TestExampleConfigValidates(t *testing.T) {
	examplePath := filepath.Join("..", "examples", "mi-mcp.example.yaml")
	env := []string{
		"GITHUB_TOKEN=test-gh",
		"WEATHER_API_KEY=test-weather",
		"BILLING_CLIENT_ID=test-cid",
		"BILLING_CLIENT_SECRET=test-csec",
		"CATALOG_USER=test-user",
		"CATALOG_PASSWORD=test-pass",
	}

	stdout, stderr, err := runCLI(t, "", env, "validate", "--config", examplePath)
	if err != nil {
		t.Fatalf("example config failed validation: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "4 API(s), 6 tool(s)") {
		t.Errorf("unexpected validate summary: %s", stdout)
	}
}

func TestCLIFlagsAndErrors(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mi-mcp.yaml")
	if _, stderr, err := runCLI(t, "", nil, "init", "--config", cfgPath); err != nil {
		t.Fatalf("init: %v\nstderr: %s", err, stderr)
	}

	tests := []struct {
		name    string
		env     []string
		args    []string
		wantOut string
		wantErr string
	}{
		{
			name:    "help flag",
			args:    []string{"--help"},
			wantOut: "mi-mcp validate",
		},
		{
			name:    "unknown subcommand",
			args:    []string{"bogus"},
			wantErr: `unknown subcommand "bogus"`,
		},
		{
			name:    "default serve rejects invalid transport override",
			env:     []string{"EXAMPLE_API_TOKEN=tok"},
			args:    []string{"--config", cfgPath, "--transport", "sse"},
			wantErr: "server.transport",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, err := runCLI(t, "", tc.env, tc.args...)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(stderr, tc.wantErr) {
					t.Fatalf("stderr = %q, want substring %q", stderr, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v\nstderr: %s", err, stderr)
			}
			if tc.wantOut != "" && !strings.Contains(stdout, tc.wantOut) {
				t.Errorf("stdout = %q, want substring %q", stdout, tc.wantOut)
			}
		})
	}
}
