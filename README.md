# Mi MCP (`mi-mcp`)

## About

**Mi MCP** (`mi-mcp`) is a single-binary, local [Model Context Protocol (MCP)](https://modelcontextprotocol.io) server that lets you connect your own REST and GraphQL APIs into a personal MCP server using a declarative YAML file (`mi-mcp.yaml`). It compiles to a native executable with zero runtime dependencies—no Node.js, `npm`, or Python required.

## Features

- **Declarative YAML config (`mi-mcp.yaml`)** for REST endpoints (`tools`) and GraphQL queries/mutations (`operations`)
- **Fail-fast `${ENV_VAR}` substitution** across secrets, tokens, URLs, and headers
- **Built-in auth providers**: `none`, `api_key` (header or query), `bearer`, `basic`, and `oauth2` (`client_credentials` with thread-safe token caching and pre-expiry refresh)
- **Automatic JSON Schema generation** from typed input parameters (`params` / `variables`)—no output/response schema required
- **Execution guardrails**: configurable HTTP timeouts, non-2xx status reporting, GraphQL `errors` surfacing, UTF-8-safe response truncation, and secret-safe errors
- **Dual transports**: `stdio` (default for local MCP clients) and `streamable-http` (bound to `127.0.0.1:8080/mcp` by default)
- **Interactive & validation CLI**: `serve`, `init`, `add`, and `validate`

## Stack

- **Language:** Go (`go 1.25+`, standard-library-first HTTP & CLI)
- **MCP SDK:** Official Go MCP SDK ([`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk))
- **Config Parsing:** [`gopkg.in/yaml.v3`](https://pkg.go.dev/gopkg.in/yaml.v3) with strict field checking
- **Transports:** MCP `stdio` and Streamable HTTP (`mcp.NewStreamableHTTPHandler`)

## Installation

### From GitHub Releases

Download the pre-built binary for your OS/architecture from the [Releases](https://github.com/NicholasRaynes/mi-mcp/releases) page, place it on your `PATH`, and make it executable.

### Using `go install`

```sh
go install github.com/NicholasRaynes/mi-mcp/cmd/mi-mcp@latest
```

### Build from source

```sh
git clone https://github.com/NicholasRaynes/mi-mcp.git
cd mi-mcp
go build -o mi-mcp ./cmd/mi-mcp
```

### On Windows PowerShell:

```powershell
go build -o mi-mcp.exe .\cmd\mi-mcp
```

## Quickstart

1. Generate a starter `mi-mcp.yaml` and `.env.example`:

   ```sh
   mi-mcp init
   ```

2. Edit `mi-mcp.yaml` (or use `mi-mcp add` interactively to append a REST or GraphQL API):

   ```sh
   mi-mcp add
   ```

3. Export the environment variables referenced in your config (for example `EXAMPLE_API_TOKEN`) and validate before running:

   ```sh
   export EXAMPLE_API_TOKEN="your-token"
   mi-mcp validate
   ```

4. Start the MCP server:

   ```sh
   # Default: stdio transport using ./mi-mcp.yaml
   mi-mcp serve

   # Or use Streamable HTTP transport
   mi-mcp serve --transport streamable-http --listen 127.0.0.1:8080
   ```

Running `mi-mcp` with no subcommand defaults to `mi-mcp serve`.

## CLI Commands

| Command | Description |
| --- | --- |
| `mi-mcp [serve]` | Start the MCP server (`--config`, `--transport`, `--listen`) |
| `mi-mcp init` | Create starter `mi-mcp.yaml` and `.env.example` (`--config`, `--force`) |
| `mi-mcp add` | Interactively append a REST or GraphQL API and tool/operation (`--config`) |
| `mi-mcp validate` | Validate YAML syntax, schema rules, and required `${ENV_VAR}` values (`--config`) |

## MCP Client Configuration

Below are setup steps for the 5 most popular MCP clients. Replace `/path/to/mi-mcp` (e.g. `C:\\Users\\you\\bin\\mi-mcp.exe` on Windows) and `/path/to/mi-mcp.yaml` with your local paths.

> **Tip:** Run `mi-mcp validate --config /path/to/mi-mcp.yaml` first (with your env vars set) to confirm your config loads cleanly before wiring up a client.

### 1. Claude Desktop (`stdio`)

1. Open your Claude Desktop config file:
   - **macOS:** `~/Library/Application Support/Claude/claude_desktop_config.json`
   - **Windows:** `%APPDATA%\Claude\claude_desktop_config.json`
2. Add `mi-mcp` under `"mcpServers"`:

   ```json
   {
     "mcpServers": {
       "mi-mcp": {
         "command": "/path/to/mi-mcp",
         "args": ["serve", "--config", "/path/to/mi-mcp.yaml"],
         "env": {
           "GITHUB_TOKEN": "ghp_your_token_here"
         }
       }
     }
   }
   ```

3. Fully restart Claude Desktop to load your tools.

### 2. VS Code (GitHub Copilot)

1. Create `.vscode/mcp.json` in your workspace (or run **MCP: Open User Configuration** from the Command Palette for global config).
2. Add `mi-mcp` under `"servers"`:

   **`stdio` (recommended for local use):**

   ```json
   {
     "servers": {
       "mi-mcp": {
         "type": "stdio",
         "command": "/path/to/mi-mcp",
         "args": ["serve", "--config", "/path/to/mi-mcp.yaml"],
         "env": {
           "GITHUB_TOKEN": "ghp_your_token_here"
         }
       }
     }
   }
   ```

   **`streamable-http` (when running `mi-mcp serve --transport streamable-http` separately):**

   ```json
   {
     "servers": {
       "mi-mcp": {
         "type": "http",
         "url": "http://127.0.0.1:8080/mcp"
       }
     }
   }
   ```

3. Click **Start** in `.vscode/mcp.json` or open Copilot Chat in Agent mode.

### 3. Cursor

1. Open Cursor MCP settings (`Settings > Cursor Settings > MCP`) or edit `~/.cursor/mcp.json` (global) / `.cursor/mcp.json` (project).
2. Add `mi-mcp` under `"mcpServers"`:

   **`stdio`:**

   ```json
   {
     "mcpServers": {
       "mi-mcp": {
         "command": "/path/to/mi-mcp",
         "args": ["serve", "--config", "/path/to/mi-mcp.yaml"],
         "env": {
           "GITHUB_TOKEN": "ghp_your_token_here"
         }
       }
     }
   }
   ```

   **`streamable-http`:**

   ```json
   {
     "mcpServers": {
       "mi-mcp": {
         "url": "http://127.0.0.1:8080/mcp"
       }
     }
   }
   ```

3. Refresh the MCP server toggle in Cursor Settings if tools do not appear immediately.

### 4. Claude Code

Add `mi-mcp` directly via the `claude mcp add` CLI (or commit `.mcp.json` at your repo root):

- **`stdio`:**

  ```sh
  claude mcp add mi-mcp -e GITHUB_TOKEN=ghp_your_token_here -- /path/to/mi-mcp serve --config /path/to/mi-mcp.yaml
  ```

- **`streamable-http`** (with `mi-mcp serve --transport streamable-http` running):

  ```sh
  claude mcp add --transport http mi-mcp http://127.0.0.1:8080/mcp
  ```

Verify registration with `claude mcp list`.

### 5. Windsurf

1. Open Windsurf MCP settings (`Cascade > MCP Servers > View raw config`) or edit `~/.codeium/windsurf/mcp_config.json`.
2. Add `mi-mcp` under `"mcpServers"`:

   **`stdio`:**

   ```json
   {
     "mcpServers": {
       "mi-mcp": {
         "command": "/path/to/mi-mcp",
         "args": ["serve", "--config", "/path/to/mi-mcp.yaml"],
         "env": {
           "GITHUB_TOKEN": "ghp_your_token_here"
         }
       }
     }
   }
   ```

   **`streamable-http`:**

   ```json
   {
     "mcpServers": {
       "mi-mcp": {
         "serverUrl": "http://127.0.0.1:8080/mcp"
       }
     }
   }
   ```

3. Click **Refresh** in Windsurf's MCP panel.

## Configuration Reference

See [examples/mi-mcp.example.yaml](examples/mi-mcp.example.yaml) for a complete working example covering REST, GraphQL, and all auth types.

- **Inputs vs. Responses:** Only declare input parameters (`params` on REST tools, `variables` on GraphQL operations)—omit them entirely for endpoints with no inputs. You do **not** need to define output or response schemas in YAML; `mi-mcp` automatically formats and size-bounds upstream JSON/text responses in the MCP tool result.

### Top-Level Structure

- `server.name` (default: `"mi-mcp"`)
- `server.version` (default: `"0.1.0"`)
- `server.transport` (`"stdio"` default, or `"streamable-http"`)
- `server.http.listen` (default: `"127.0.0.1:8080"`)
- `server.http.path` (default: `"/mcp"`)
- `server.max_response_bytes` (default: `32768`)
- `apis`: list of REST (`type: rest` with `tools`) or GraphQL (`type: graphql` with `operations`) APIs.

### Auth Types

| `auth.type` | Required Fields | Optional Fields |
| --- | --- | --- |
| `none` | — | — |
| `api_key` | `in` (`header` \| `query`), `name`, `value` | — |
| `bearer` | `token` | — |
| `basic` | `username`, `password` | — |
| `oauth2` | `token_url`, `client_id`, `client_secret` | `scopes` |

### Environment Variables

Any string field (tokens, client secrets, base URLs, headers, paths) can reference `${ENV_VAR}` placeholders. `mi-mcp` fails fast at startup or during `mi-mcp validate` if any referenced environment variable is unset.

## Development

Run the full test suite (including CLI integration tests in `tests/`):

```sh
go test -v ./...
```
