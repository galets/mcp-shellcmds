package shellcmds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type speclessInput struct {
	Args  []string `json:"args,omitempty"`
	Stdin string   `json:"stdin,omitempty"`
}

func makeToolHandler(cmd Command) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var (
			args  []string
			stdin string
		)
		if cmd.Spec != nil {
			var err error
			args, stdin, err = cmd.Spec.BuildArgs(req.Params.Arguments)
			if err != nil {
				return errorResult(err.Error()), nil
			}
		} else {
			var in speclessInput
			if len(req.Params.Arguments) > 0 {
				if err := json.Unmarshal(req.Params.Arguments, &in); err != nil {
					return errorResult(fmt.Sprintf("invalid arguments: %v", err)), nil
				}
			}
			args = in.Args
			stdin = in.Stdin
		}

		out, err := executeCommand(ctx, cmd, args, stdin)
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				msg := formatExitError(out, exitErr.ExitCode())
				return errorResult(msg), nil
			}
			if out != "" {
				return errorResult(fmt.Sprintf("%s\n%v", out, err)), nil
			}
			return errorResult(err.Error()), nil
		}

		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: out}},
		}, nil
	}
}

func executeCommand(ctx context.Context, cmd Command, args []string, stdin string) (string, error) {
	c := exec.CommandContext(ctx, cmd.Path, args...)
	c.Dir = cmd.Dir
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	out, err := c.CombinedOutput()
	return string(out), err
}

func formatExitError(output string, exitCode int) string {
	if output == "" {
		return fmt.Sprintf("exit status %d", exitCode)
	}
	if !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	return fmt.Sprintf("%sexit status %d", output, exitCode)
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
	}
}
