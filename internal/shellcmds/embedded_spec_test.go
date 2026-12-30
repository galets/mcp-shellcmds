package shellcmds_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/galets/mcp-shellcmds/internal/shellcmds"
)

func TestEmbeddedSpecWithShebangDiscoveryAndExecution(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "restart-service", `#!/bin/sh

# ---
# description: Restart the target service
# stdin: true
# params:
#   - name: service
#     type: string
#     required: true
#     description: Service name to restart
#     enum: [api, worker]
#   - name: force
#     type: boolean
#     description: Force restart
# ---
printf "args=%s stdin=" "$*"
cat
`)

	session, _ := startTestClient(t, dir)

	listRes, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(listRes.Tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(listRes.Tools))
	}

	tool := listRes.Tools[0]
	if tool.Name != "restart-service" {
		t.Fatalf("tool name = %q, want %q", tool.Name, "restart-service")
	}
	if tool.Description != "Restart the target service" {
		t.Errorf("tool description = %q, want %q", tool.Description, "Restart the target service")
	}

	schema, ok := tool.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("inputSchema type = %T, want map[string]any", tool.InputSchema)
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("properties missing or wrong type: %T", schema["properties"])
	}
	svcProp, ok := props["service"].(map[string]any)
	if !ok || svcProp["type"] != "string" {
		t.Errorf("service prop = %#v, want string", props["service"])
	}
	if _, ok := props["stdin"].(map[string]any); !ok {
		t.Errorf("expected stdin property in schema: %#v", props)
	}

	callRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "restart-service",
		Arguments: map[string]any{
			"service": "api",
			"force":   true,
			"stdin":   "reason=deploy",
		},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("expected IsError=false, got content: %+v", callRes.Content)
	}
	text := callRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "args=--service api --force stdin=reason=deploy") {
		t.Errorf("unexpected output: %q", text)
	}
}

func TestEmbeddedSpecWithoutShebangAndMatchesSidecarSchema(t *testing.T) {
	dir := t.TempDir()

	// No shebang, leading blank line, mix of `#key` and `# key` indentation.
	writeExecutable(t, dir, "no-shebang", `
# ---
#description: Read a config profile
#params:
#  - name: profile
#    type: string
#    required: true
#    pass_as: positional
#    description: Profile name
# ---
echo "profile=$1"
`)

	// Identical spec as a sidecar YAML for schema parity check.
	writeExecutable(t, dir, "sidecar-cmd", "#!/bin/sh\necho \"profile=$1\"\n")
	sidecarYAML := `description: Read a config profile
params:
  - name: profile
    type: string
    required: true
    pass_as: positional
    description: Profile name
`
	if err := os.WriteFile(filepath.Join(dir, "sidecar-cmd.yaml"), []byte(sidecarYAML), 0o644); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}

	session, _ := startTestClient(t, dir)
	listRes, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	tools := make(map[string]*mcp.Tool, len(listRes.Tools))
	for _, tool := range listRes.Tools {
		tools[tool.Name] = tool
	}

	emb := tools["no-shebang"]
	side := tools["sidecar-cmd"]
	if emb == nil || side == nil {
		t.Fatalf("expected both no-shebang and sidecar-cmd tools, got %v", tools)
	}
	if emb.Description != side.Description {
		t.Errorf("description mismatch: embedded=%q sidecar=%q", emb.Description, side.Description)
	}
	if !reflect.DeepEqual(emb.InputSchema, side.InputSchema) {
		t.Errorf("schema mismatch:\nembedded: %#v\nsidecar:  %#v", emb.InputSchema, side.InputSchema)
	}
}

func TestEmbeddedSpecUnclosedDelimiterFailsFast(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "unclosed", `#!/bin/sh
# ---
# description: Missing closing delimiter
echo hi
`)

	_, err := shellcmds.New(dir)
	if err == nil {
		t.Fatal("expected error for unclosed embedded spec delimiter, got nil")
	}
	if !strings.Contains(err.Error(), "unclosed") {
		t.Errorf("expected error mentioning unclosed delimiter, got: %v", err)
	}
}

func TestEmbeddedSpecInvalidYAMLFailsFast(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{
			name: "malformed-yaml",
			content: `#!/bin/sh
# ---
# description: [unterminated
# ---
echo hi
`,
		},
		{
			name: "unknown-field",
			content: `#!/bin/sh
# ---
# bogus_field: true
# ---
echo hi
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeExecutable(t, dir, tc.name, tc.content)

			if _, err := shellcmds.New(dir); err == nil {
				t.Fatalf("expected startup error for %s, got nil", tc.name)
			}
		})
	}
}

func TestEmbeddedAndSidecarConflictFailsFast(t *testing.T) {
	for _, ext := range []string{".yaml", ".yml"} {
		t.Run(ext, func(t *testing.T) {
			dir := t.TempDir()
			writeExecutable(t, dir, "dup", `#!/bin/sh
# ---
# description: Embedded description
# ---
echo hi
`)
			sidecarPath := filepath.Join(dir, "dup"+ext)
			if err := os.WriteFile(sidecarPath, []byte("description: Sidecar description\n"), 0o644); err != nil {
				t.Fatalf("write sidecar: %v", err)
			}

			_, err := shellcmds.New(dir)
			if err == nil {
				t.Fatalf("expected conflict error for embedded + sidecar %s, got nil", ext)
			}
			if !strings.Contains(err.Error(), "both") {
				t.Errorf("expected error mentioning both embedded and sidecar spec, got: %v", err)
			}
		})
	}
}

func TestEmbeddedSpecDelimiterAfterCodeFallsBackToSpecless(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "late-marker", `#!/bin/sh
echo "hello $*"
# ---
# description: Not an embedded spec
# ---
`)

	session, _ := startTestClient(t, dir)
	listRes, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(listRes.Tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(listRes.Tools))
	}
	tool := listRes.Tools[0]
	if tool.Description != "Execute command late-marker" {
		t.Errorf("description = %q, want spec-less default", tool.Description)
	}
	schema := tool.InputSchema.(map[string]any)
	props := schema["properties"].(map[string]any)
	if _, ok := props["args"]; !ok {
		t.Errorf("expected spec-less args property, got %#v", props)
	}
	if _, ok := props["stdin"]; !ok {
		t.Errorf("expected spec-less stdin property, got %#v", props)
	}
}
