package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/NicholasRaynes/mi-mcp/internal/config"
	"github.com/NicholasRaynes/mi-mcp/internal/mcpserver"
)

const defaultConfigPath = "mi-mcp.yaml"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) == 0 {
		return runServe(ctx, args, errOut)
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printUsage(out)
		return nil
	}
	if strings.HasPrefix(args[0], "-") {
		return runServe(ctx, args, errOut)
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "serve":
		return runServe(ctx, rest, errOut)
	case "init":
		return runInitCmd(rest, out)
	case "add":
		return runAddCmd(rest, in, out)
	case "validate":
		return runValidate(rest, out)
	default:
		printUsage(errOut)
		return fmt.Errorf("unknown subcommand %q", sub)
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, `mi-mcp - Local MCP server for REST and GraphQL APIs

Usage:
  mi-mcp [serve] [--config mi-mcp.yaml] [--transport stdio|streamable-http] [--listen 127.0.0.1:8080]
  mi-mcp init     [--config mi-mcp.yaml] [--force]
  mi-mcp add      [--config mi-mcp.yaml]
  mi-mcp validate [--config mi-mcp.yaml]`)
}

func runServe(ctx context.Context, args []string, errOut io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(errOut)
	cfgPath := fs.String("config", defaultConfigPath, "path to mi-mcp YAML config")
	transport := fs.String("transport", "", "transport override: stdio or streamable-http")
	listen := fs.String("listen", "", "HTTP listen address override (for streamable-http)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	if *transport != "" {
		cfg.Server.Transport = strings.ToLower(strings.TrimSpace(*transport))
	}
	if *listen != "" {
		cfg.Server.HTTP.Listen = strings.TrimSpace(*listen)
	}
	if err := config.Validate(cfg); err != nil {
		return err
	}

	return mcpserver.Serve(ctx, cfg, errOut)
}

func runValidate(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(out)
	cfgPath := fs.String("config", defaultConfigPath, "path to mi-mcp YAML config")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	toolCount := 0
	for _, api := range cfg.APIs {
		toolCount += len(api.Tools) + len(api.Operations)
	}
	_, _ = fmt.Fprintf(out, "Config valid (%s): %d API(s), %d tool(s)\n", *cfgPath, len(cfg.APIs), toolCount)
	return nil
}
