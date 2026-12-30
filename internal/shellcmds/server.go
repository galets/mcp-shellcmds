package shellcmds

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server exposes discovered Commands as MCP tools over Streamable HTTP at /mcp.
type Server struct {
	commandsDir string
	mcpServer   *mcp.Server
	httpHandler http.Handler
}

// New discovers Commands in commandsDir and constructs a Server ready to serve
// the Streamable HTTP MCP endpoint at /mcp.
func New(commandsDir string) (*Server, error) {
	absDir, commands, err := DiscoverCommands(commandsDir)
	if err != nil {
		return nil, err
	}

	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "mcp-shellcmds",
		Version: "0.1.0",
	}, nil)

	for _, cmd := range commands {
		mcpServer.AddTool(&mcp.Tool{
			Name:        cmd.Name,
			Description: cmd.Description,
			InputSchema: cmd.InputSchema,
		}, makeToolHandler(cmd))
	}

	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, nil)

	mux := http.NewServeMux()
	mux.Handle("/mcp", streamable)

	return &Server{
		commandsDir: absDir,
		mcpServer:   mcpServer,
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
