package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"

	"github.com/galets/mcp-shellcmds/internal/shellcmds"
)

var version = "dev"

type config struct {
	host                       string
	port                       int
	commandsDir                string
	disableLocalhostProtection bool
	showVersion                bool
}

func parseConfig(args []string, stderr io.Writer) (config, error) {
	fs := flag.NewFlagSet("mcp-shellcmds", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var cfg config
	fs.StringVar(&cfg.host, "host", "127.0.0.1", "Host address to bind")
	fs.IntVar(&cfg.port, "port", 8080, "Port to listen on")
	fs.StringVar(&cfg.commandsDir, "commands-dir", "./commands", "Directory containing executable Commands")
	fs.BoolVar(&cfg.disableLocalhostProtection, "disable-localhost-protection", false, "Disable MCP localhost/DNS rebinding Host header protection (use only behind a trusted reverse proxy)")
	fs.BoolVar(&cfg.showVersion, "version", false, "Print version and exit")

	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	return cfg, nil
}

func run(args []string, stdout, stderr io.Writer, serve func(addr string, handler http.Handler) error) int {
	cfg, err := parseConfig(args, stderr)
	if err != nil {
		return 2
	}

	if cfg.showVersion {
		fmt.Fprintf(stdout, "mcp-shellcmds %s\n", version)
		return 0
	}

	srv, err := shellcmds.New(
		cfg.commandsDir,
		shellcmds.WithVersion(version),
		shellcmds.WithDisableLocalhostProtection(cfg.disableLocalhostProtection),
	)
	if err != nil {
		fmt.Fprintf(stderr, "mcp-shellcmds: %v\n", err)
		return 1
	}

	addr := net.JoinHostPort(cfg.host, strconv.Itoa(cfg.port))
	fmt.Fprintf(stderr, "mcp-shellcmds %s listening on http://%s/mcp (commands dir: %s)\n", version, addr, srv.CommandsDir())
	if err := serve(addr, srv.Handler()); err != nil {
		fmt.Fprintf(stderr, "mcp-shellcmds: %v\n", err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, http.ListenAndServe))
}
