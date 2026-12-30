package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"

	"github.com/galets/mcp-shellcmds/internal/shellcmds"
)

func main() {
	host := flag.String("host", "127.0.0.1", "Host address to bind")
	port := flag.Int("port", 8080, "Port to listen on")
	commandsDir := flag.String("commands-dir", "./commands", "Directory containing executable Commands")
	disableLocalhostProtection := flag.Bool("disable-localhost-protection", false, "Disable MCP localhost/DNS rebinding Host header protection (use only behind a trusted reverse proxy)")
	flag.Parse()

	srv, err := shellcmds.New(*commandsDir, shellcmds.WithDisableLocalhostProtection(*disableLocalhostProtection))
	if err != nil {
		fmt.Fprintf(os.Stderr, "mcp-shellcmds: %v\n", err)
		os.Exit(1)
	}

	addr := net.JoinHostPort(*host, strconv.Itoa(*port))
	fmt.Fprintf(os.Stderr, "mcp-shellcmds listening on http://%s/mcp (commands dir: %s)\n", addr, srv.CommandsDir())
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		fmt.Fprintf(os.Stderr, "mcp-shellcmds: %v\n", err)
		os.Exit(1)
	}
}
