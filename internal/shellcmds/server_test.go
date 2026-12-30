package shellcmds_test

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/galets/mcp-shellcmds/internal/shellcmds"
)

func writeExecutable(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write executable %s: %v", name, err)
	}
	return path
}

func startTestClient(t *testing.T, dir string) (*mcp.ClientSession, string) {
	t.Helper()
	srv, err := shellcmds.New(dir)
	if err != nil {
		t.Fatalf("shellcmds.New(%q): %v", dir, err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: ts.URL + "/mcp",
	}, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, srv.CommandsDir()
}

func TestNewFailsForMissingOrNonDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := shellcmds.New(missing); err == nil {
		t.Fatalf("expected error for missing directory %q, got nil", missing)
	}

	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("hi"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if _, err := shellcmds.New(file); err == nil {
		t.Fatalf("expected error for file path %q, got nil", file)
	}
}

func TestListToolsDiscoversCommandsAndIgnoresOthers(t *testing.T) {
	dir := t.TempDir()
	extDir := t.TempDir()

	writeExecutable(t, dir, "echo.sh", "#!/bin/sh\necho hi\n")
	target := writeExecutable(t, extDir, "linked-cmd", "#!/bin/sh\necho linked\n")
	if err := os.Symlink(target, filepath.Join(dir, "link-to-cmd")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	// Ignored entries.
	writeExecutable(t, dir, ".hidden", "#!/bin/sh\necho hidden\n")
	if err := os.WriteFile(filepath.Join(dir, "not-exec"), []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatalf("write non-exec: %v", err)
	}
	subDir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	writeExecutable(t, subDir, "nested", "#!/bin/sh\necho nested\n")

	session, _ := startTestClient(t, dir)
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	got := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		got[tool.Name] = tool
	}

	if len(got) != 2 {
		t.Fatalf("expected 2 tools, got %d: %+v", len(got), res.Tools)
	}
	for _, name := range []string{"echo.sh", "link-to-cmd"} {
		tool, ok := got[name]
		if !ok {
			t.Fatalf("expected tool %q to be listed, got %v", name, got)
		}
		wantDesc := "Execute command " + name
		if tool.Description != wantDesc {
			t.Errorf("tool %q description = %q, want %q", name, tool.Description, wantDesc)
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("tool %q inputSchema type = %T, want map[string]any", name, tool.InputSchema)
		}
		if schema["type"] != "object" {
			t.Errorf("tool %q schema type = %v, want object", name, schema["type"])
		}
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("tool %q properties missing or wrong type: %T", name, schema["properties"])
		}
		argsProp, ok := props["args"].(map[string]any)
		if !ok || argsProp["type"] != "array" {
			t.Errorf("tool %q args schema = %#v, want array", name, props["args"])
		}
		stdinProp, ok := props["stdin"].(map[string]any)
		if !ok || stdinProp["type"] != "string" {
			t.Errorf("tool %q stdin schema = %#v, want string", name, props["stdin"])
		}
	}
}

func firstText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("expected 1 content block, got %d: %+v", len(res.Content), res.Content)
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected *mcp.TextContent, got %T", res.Content[0])
	}
	return tc.Text
}

func TestCallToolArgsStdinCwdAndMergedOutput(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "inspect", `#!/bin/sh
echo "cwd=$(pwd)"
echo "count=$#"
for a in "$@"; do
  printf "arg=<%s>\n" "$a"
done
echo "err-line" >&2
cat
`)

	session, absDir := startTestClient(t, dir)
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "inspect",
		Arguments: map[string]any{
			"args":  []string{"hello", "; echo pwned", "$(id)"},
			"stdin": "from-stdin\n",
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected IsError=false, got true: %s", firstText(t, res))
	}

	out := firstText(t, res)
	for _, want := range []string{
		"cwd=" + absDir,
		"count=3",
		"arg=<hello>",
		"arg=<; echo pwned>",
		"arg=<$(id)>",
		"err-line",
		"from-stdin",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\ngot:\n%s", want, out)
		}
	}
}

func TestCallToolNonZeroExitSetsIsError(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "fail", `#!/bin/sh
echo "stdout msg"
echo "stderr msg" >&2
exit 42
`)

	session, _ := startTestClient(t, dir)
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "fail",
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected IsError=true, got false: %s", firstText(t, res))
	}

	out := firstText(t, res)
	for _, want := range []string{"stdout msg", "stderr msg", "42"} {
		if !strings.Contains(out, want) {
			t.Errorf("error output missing %q\ngot:\n%s", want, out)
		}
	}
}
