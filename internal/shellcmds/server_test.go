package shellcmds_test

import (
	"context"
	"net/http"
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

func startTestClient(t *testing.T, dir string, opts ...shellcmds.Option) (*mcp.ClientSession, string) {
	t.Helper()
	srv, err := shellcmds.New(dir, opts...)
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

func writeFile(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write file %s: %v", name, err)
	}
	return path
}

func TestSidecarYamlAndYmlSchemaGeneration(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "deploy", "#!/bin/sh\necho ok\n")
	writeFile(t, dir, "deploy.yaml", `
description: Deploy a service
timeout: 30s
stdin: true
extra_args: true
params:
  - name: env
    type: string
    required: true
    description: Target environment
    enum: [dev, staging, prod]
  - name: replicas
    type: integer
    default: 2
  - name: ratio
    type: number
    default: 0.5
  - name: dry_run
    type: boolean
    default: false
`, 0o644)

	writeExecutable(t, dir, "read-config", "#!/bin/sh\necho cfg\n")
	writeFile(t, dir, "read-config.yml", `
params:
  - name: profile
    type: string
    pass_as: positional
`, 0o644)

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
		t.Fatalf("expected 2 tools (sidecars must not be listed), got %d: %v", len(got), got)
	}

	deploy, ok := got["deploy"]
	if !ok {
		t.Fatalf("missing tool deploy")
	}
	if deploy.Description != "Deploy a service" {
		t.Errorf("deploy description = %q, want %q", deploy.Description, "Deploy a service")
	}
	schema := deploy.InputSchema.(map[string]any)
	props := schema["properties"].(map[string]any)

	if _, ok := props["stdin"]; !ok {
		t.Errorf("deploy schema missing stdin property")
	}
	if _, ok := props["args"]; !ok {
		t.Errorf("deploy schema missing args property")
	}
	envProp := props["env"].(map[string]any)
	if envProp["type"] != "string" || envProp["description"] != "Target environment" {
		t.Errorf("env prop = %#v", envProp)
	}
	enumSlice, ok := envProp["enum"].([]any)
	if !ok || len(enumSlice) != 3 || enumSlice[0] != "dev" || enumSlice[2] != "prod" {
		t.Errorf("env enum = %#v, want [dev staging prod]", envProp["enum"])
	}
	reqSlice, ok := schema["required"].([]any)
	if !ok || len(reqSlice) != 1 || reqSlice[0] != "env" {
		t.Errorf("deploy required = %#v, want [env]", schema["required"])
	}
	if repProp := props["replicas"].(map[string]any); repProp["default"] != float64(2) {
		t.Errorf("replicas default = %#v (%T), want 2", repProp["default"], repProp["default"])
	}
	if ratioProp := props["ratio"].(map[string]any); ratioProp["default"] != float64(0.5) {
		t.Errorf("ratio default = %#v (%T), want 0.5", ratioProp["default"], ratioProp["default"])
	}
	if dryProp := props["dry_run"].(map[string]any); dryProp["default"] != false {
		t.Errorf("dry_run default = %#v (%T), want false", dryProp["default"], dryProp["default"])
	}

	readCfg, ok := got["read-config"]
	if !ok {
		t.Fatalf("missing tool read-config")
	}
	if readCfg.Description != "Execute command read-config" {
		t.Errorf("read-config default description = %q, want %q", readCfg.Description, "Execute command read-config")
	}
	rcProps := readCfg.InputSchema.(map[string]any)["properties"].(map[string]any)
	if _, ok := rcProps["stdin"]; ok {
		t.Errorf("read-config schema must not include stdin when stdin defaults to false")
	}
	if _, ok := rcProps["args"]; ok {
		t.Errorf("read-config schema must not include args when extra_args defaults to false")
	}
	if _, ok := rcProps["profile"]; !ok {
		t.Errorf("read-config schema missing profile property")
	}
}

func TestNewFailsOnInvalidSidecarSpecs(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{
			name: "orphan yaml sidecar",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "ghost.yaml", "description: orphan\n", 0o644)
			},
		},
		{
			name: "orphan yml sidecar",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "ghost.yml", "description: orphan\n", 0o644)
			},
		},
		{
			name: "sidecar targeting non-executable file",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "script", "#!/bin/sh\necho hi\n", 0o644)
				writeFile(t, dir, "script.yaml", "description: target not exec\n", 0o644)
			},
		},
		{
			name: "both yaml and yml sidecars for same command",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "description: one\n", 0o644)
				writeFile(t, dir, "cmd.yml", "description: two\n", 0o644)
			},
		},
		{
			name: "invalid yaml syntax",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "params: [unclosed\n", 0o644)
			},
		},
		{
			name: "unknown top-level field",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "bogus: true\n", 0o644)
			},
		},
		{
			name: "missing param name",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "params:\n  - type: string\n", 0o644)
			},
		},
		{
			name: "unknown param type",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "params:\n  - name: x\n    type: array\n", 0o644)
			},
		},
		{
			name: "duplicate param names",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "params:\n  - name: x\n    type: string\n  - name: x\n    type: integer\n", 0o644)
			},
		},
		{
			name: "invalid pass_as",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "params:\n  - name: x\n    type: string\n    pass_as: env\n", 0o644)
			},
		},
		{
			name: "invalid timeout syntax",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "timeout: soon\n", 0o644)
			},
		},
		{
			name: "zero timeout",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "timeout: 0s\n", 0o644)
			},
		},
		{
			name: "negative timeout",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "timeout: -5s\n", 0o644)
			},
		},
		{
			name: "mismatched enum scalar type",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "params:\n  - name: n\n    type: integer\n    enum: [1, \"two\"]\n", 0o644)
			},
		},
		{
			name: "mismatched default scalar type",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "params:\n  - name: n\n    type: integer\n    default: 1.5\n", 0o644)
			},
		},
		{
			name: "default not in enum",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "cmd", "#!/bin/sh\necho hi\n")
				writeFile(t, dir, "cmd.yaml", "params:\n  - name: env\n    type: string\n    enum: [dev, prod]\n    default: staging\n", 0o644)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			if _, err := shellcmds.New(dir); err == nil {
				t.Fatalf("expected shellcmds.New to fail for %q, got nil", tc.name)
			}
		})
	}
}

func TestSidecarArgOrderingDefaultsBooleansAndExtraArgs(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "run", `#!/bin/sh
for a in "$@"; do
  printf "arg=<%s>\n" "$a"
done
printf "stdin=<%s>\n" "$(cat)"
`)
	writeFile(t, dir, "run.yaml", `
stdin: true
extra_args: true
params:
  - name: first_pos
    type: string
    required: true
    pass_as: positional
  - name: env
    type: string
    default: dev
    enum: [dev, prod]
  - name: count
    type: integer
    default: 3
  - name: ratio
    type: number
  - name: verbose
    type: boolean
    default: false
  - name: dry_run
    type: boolean
  - name: second_pos
    type: integer
    default: 9
    pass_as: positional
`, 0o644)

	session, _ := startTestClient(t, dir)

	// Test defaults applied, flags before positionals, false/unset bools omitted, extra_args last.
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "run",
		Arguments: map[string]any{
			"first_pos": "target",
			"ratio":     1.25,
			"dry_run":   true,
			"args":      []string{"extra1", "extra2"},
			"stdin":     "hello",
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected IsError=false, got true: %s", firstText(t, res))
	}

	got := firstText(t, res)
	want := strings.Join([]string{
		"arg=<--env>",
		"arg=<dev>",
		"arg=<--count>",
		"arg=<3>",
		"arg=<--ratio>",
		"arg=<1.25>",
		"arg=<--dry_run>",
		"arg=<target>",
		"arg=<9>",
		"arg=<extra1>",
		"arg=<extra2>",
		"stdin=<hello>",
	}, "\n") + "\n"

	if got != want {
		t.Fatalf("output mismatch\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestSidecarRuntimeValidationRejections(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "strict", `#!/bin/sh
echo should-not-run
`)
	writeFile(t, dir, "strict.yaml", `
stdin: false
extra_args: false
params:
  - name: service
    type: string
    required: true
    enum: [api, worker]
  - name: count
    type: integer
  - name: ratio
    type: number
  - name: force
    type: boolean
`, 0o644)

	session, _ := startTestClient(t, dir)

	cases := []struct {
		name string
		args map[string]any
	}{
		{
			name: "missing required param",
			args: map[string]any{},
		},
		{
			name: "undeclared field",
			args: map[string]any{"service": "api", "bogus": "x"},
		},
		{
			name: "stdin rejected when stdin false",
			args: map[string]any{"service": "api", "stdin": "hi"},
		},
		{
			name: "args rejected when extra_args false",
			args: map[string]any{"service": "api", "args": []string{"a"}},
		},
		{
			name: "value outside enum",
			args: map[string]any{"service": "db"},
		},
		{
			name: "wrong type for string",
			args: map[string]any{"service": 123},
		},
		{
			name: "float rejected for integer",
			args: map[string]any{"service": "api", "count": 1.5},
		},
		{
			name: "wrong type for number",
			args: map[string]any{"service": "api", "ratio": "fast"},
		},
		{
			name: "wrong type for boolean",
			args: map[string]any{"service": "api", "force": "yes"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      "strict",
				Arguments: tc.args,
			})
			if err != nil {
				// Protocol-level rejection is acceptable (e.g., SDK schema check).
				return
			}
			if !res.IsError {
				t.Fatalf("expected error or IsError=true for %q, got output: %s", tc.name, firstText(t, res))
			}
		})
	}
}

func TestDisableLocalhostProtection(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "hello", "#!/bin/sh\necho ok\n")

	sendWithCustomHost := func(t *testing.T, opts ...shellcmds.Option) int {
		t.Helper()
		srv, err := shellcmds.New(dir, opts...)
		if err != nil {
			t.Fatalf("shellcmds.New failed: %v", err)
		}
		ts := httptest.NewServer(srv.Handler())
		t.Cleanup(ts.Close)

		req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0.1"}}}`))
		if err != nil {
			t.Fatalf("http.NewRequest: %v", err)
		}
		req.Host = "mcp.home"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("http request failed: %v", err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	if status := sendWithCustomHost(t); status != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden by default for Host mcp.home, got %d", status)
	}
	if status := sendWithCustomHost(t, shellcmds.WithDisableLocalhostProtection(true)); status == http.StatusForbidden {
		t.Fatalf("expected non-403 status when localhost protection is disabled, got %d", status)
	}
}

func TestExamplesCommandsLoadCleanly(t *testing.T) {
	session, _ := startTestClient(t, filepath.Join("..", "..", "examples", "commands"))
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	got := make(map[string]bool, len(res.Tools))
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	for _, want := range []string{"read-config", "write-config", "restart-service"} {
		if !got[want] {
			t.Errorf("expected example Command %q to be loaded, got tools: %v", want, got)
		}
	}
}
