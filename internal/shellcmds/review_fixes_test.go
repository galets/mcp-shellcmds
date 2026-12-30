package shellcmds

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSpeclessHandlerRejectsUnknownFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "echo")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho should-not-run\n"), 0o755); err != nil {
		t.Fatalf("write executable: %v", err)
	}

	cmd := newSpeclessCommand("echo", path, dir)
	handler := makeToolHandler(cmd)

	req := &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{
			Name:      "echo",
			Arguments: json.RawMessage(`{"args":["hi"],"unexpected":"value"}`),
		},
	}

	res, err := handler(context.Background(), req)
	if err != nil {
		t.Fatalf("handler returned unexpected error: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected IsError=true for unknown field, got false")
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "unknown field") {
		t.Errorf("expected error mentioning unknown field, got %q", text)
	}
}

func TestBuildArgsRejectsNullStdinAndArgs(t *testing.T) {
	spec, err := ParseSpec("cmd", []byte(`
stdin: true
extra_args: true
`))
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "stdin null",
			raw:  `{"stdin": null}`,
			want: "stdin must be a string",
		},
		{
			name: "args null",
			raw:  `{"args": null}`,
			want: "args must be an array of strings",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := spec.BuildArgs(json.RawMessage(tc.raw))
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestParseSpecRejectsReservedParamNames(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantErr bool
	}{
		{
			name: "stdin param reserved when stdin true",
			yaml: `
stdin: true
params:
  - name: stdin
    type: string
`,
			wantErr: true,
		},
		{
			name: "args param reserved when extra_args true",
			yaml: `
extra_args: true
params:
  - name: args
    type: string
`,
			wantErr: true,
		},
		{
			name: "stdin param allowed when stdin false",
			yaml: `
stdin: false
params:
  - name: stdin
    type: string
`,
			wantErr: false,
		},
		{
			name: "args param allowed when extra_args false",
			yaml: `
extra_args: false
params:
  - name: args
    type: string
`,
			wantErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseSpec("cmd", []byte(tc.yaml))
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
		})
	}
}

type binaryNoNewlineReader struct {
	reads int
}

func (r *binaryNoNewlineReader) Read(p []byte) (int, error) {
	r.reads++
	if r.reads == 1 {
		// ELF header magic followed by non-newline bytes.
		hdr := []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}
		return copy(p, hdr), nil
	}
	// If extractEmbeddedSpec tries to read past the first chunk looking for '\n',
	// fill with zero bytes until test fails.
	if r.reads > 2 {
		return 0, os.ErrDeadlineExceeded
	}
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestExtractEmbeddedSpecBailsOutEarlyOnBinary(t *testing.T) {
	r := &binaryNoNewlineReader{}
	data, found, err := extractEmbeddedSpec(r)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if found {
		t.Fatalf("expected found=false for binary input, got true (%q)", data)
	}
	if r.reads != 1 {
		t.Errorf("expected early bailout after 1 read, got %d reads", r.reads)
	}
}

func TestDiscoverCommandsDeterministicSidecarErrors(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"zeta.yaml", "alpha.yaml", "mid.yaml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("description: orphan\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	for i := 0; i < 20; i++ {
		_, _, err := DiscoverCommands(dir)
		if err == nil {
			t.Fatalf("expected error on iteration %d, got nil", i)
		}
		if !strings.Contains(err.Error(), "alpha.yaml") {
			t.Fatalf("iteration %d: expected deterministic first error for alpha.yaml, got: %v", i, err)
		}
	}
}
