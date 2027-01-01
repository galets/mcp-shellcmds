package shellcmds

import (
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server exposes discovered Commands as MCP tools over Streamable HTTP at /mcp.
type Server struct {
	commandsDir string
	httpHandler http.Handler
}

// Option configures a Server constructed by New.
type Option func(*serverConfig)

type serverConfig struct {
	disableLocalhostProtection bool
	version                    string
	defaultTimeout             time.Duration
}

// WithDisableLocalhostProtection configures whether the Streamable HTTP
// handler disables automatic localhost/DNS rebinding Host header protection.
// Only enable this behind a trusted reverse proxy.
func WithDisableLocalhostProtection(disable bool) Option {
	return func(c *serverConfig) {
		c.disableLocalhostProtection = disable
	}
}

// WithVersion sets the server version reported in MCP Implementation metadata.
// If unset or empty, it defaults to "dev".
func WithVersion(version string) Option {
	return func(c *serverConfig) {
		c.version = version
	}
}

// WithDefaultTimeout sets the default execution timeout for Commands that do
// not specify a timeout in their Command Spec (including spec-less Commands).
// If unset or non-positive, it defaults to 30s.
func WithDefaultTimeout(timeout time.Duration) Option {
	return func(c *serverConfig) {
		c.defaultTimeout = timeout
	}
}

// New discovers Commands in commandsDir and constructs a Server ready to serve
// the Streamable HTTP MCP endpoint at /mcp.
func New(commandsDir string, opts ...Option) (*Server, error) {
	var cfg serverConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	absDir, commands, err := DiscoverCommands(commandsDir)
	if err != nil {
		return nil, err
	}

	version := cfg.version
	if version == "" {
		version = "dev"
	}

	timeout := cfg.defaultTimeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "mcp-shellcmds",
		Version: version,
	}, nil)

	for _, cmd := range commands {
		if cmd.Timeout <= 0 {
			cmd.Timeout = timeout
		}
		mcpServer.AddTool(&mcp.Tool{
			Name:        cmd.Name,
			Description: cmd.Description,
			InputSchema: cmd.InputSchema,
		}, makeToolHandler(cmd))
	}

	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{
		DisableLocalhostProtection: cfg.disableLocalhostProtection,
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", streamable)

	return &Server{
		commandsDir: absDir,
		httpHandler: mux,
	}, nil
}

// CommandsDir returns the resolved absolute path of the Commands Directory.
func (s *Server) CommandsDir() string {
	return s.commandsDir
}

// Handler returns the HTTP handler mounting the Streamable HTTP MCP endpoint at /mcp.
func (s *Server) Handler() http.Handler {
	return s.httpHandler
}
