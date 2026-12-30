package shellcmds

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultTimeout = 30 * time.Second
	maxStdinBytes  = 1048576
	maxOutputBytes = 1048576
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
				dec := json.NewDecoder(bytes.NewReader(req.Params.Arguments))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&in); err != nil {
					return errorResult(fmt.Sprintf("invalid arguments: %v", err)), nil
				}
			}
			args = in.Args
			stdin = in.Stdin
		}

		if len(stdin) > maxStdinBytes {
			return errorResult(fmt.Sprintf("stdin exceeds maximum size of %d bytes", maxStdinBytes)), nil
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

var envAllowlist = []string{"PATH", "HOME", "USER", "LANG", "LC_ALL", "TMPDIR"}

func buildMinimalEnv() []string {
	env := make([]string, 0, len(envAllowlist))
	for _, key := range envAllowlist {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	return env
}

type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.limit - b.buf.Len()
	if rem <= 0 {
		if len(p) > 0 {
			b.truncated = true
		}
		return len(p), nil
	}
	if len(p) > rem {
		b.buf.Write(p[:rem])
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.truncated {
		return b.buf.String() + fmt.Sprintf("\n[output truncated at %d bytes]", b.limit)
	}
	return b.buf.String()
}

func executeCommand(ctx context.Context, cmd Command, args []string, stdin string) (string, error) {
	timeout := cmd.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	c := exec.CommandContext(execCtx, cmd.Path, args...)
	c.Dir = cmd.Dir
	c.Env = buildMinimalEnv()
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		return syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
	c.WaitDelay = 200 * time.Millisecond
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	out := limitedBuffer{limit: maxOutputBytes}
	c.Stdout = &out
	c.Stderr = &out

	err := c.Run()
	if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
		return out.String(), fmt.Errorf("command timed out after %s", timeout)
	}
	return out.String(), err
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
