package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRunVersionFlag(t *testing.T) {
	origVersion := version
	t.Cleanup(func() { version = origVersion })
	version = "1.2.3"

	for _, flag := range []string{"--version", "-version"} {
		t.Run(flag, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			calledServe := false

			code := run([]string{flag}, &stdout, &stderr, func(string, http.Handler) error {
				calledServe = true
				return nil
			})

			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, stderr.String())
			}
			if calledServe {
				t.Fatalf("serve should not be called with %s", flag)
			}
			if got, want := stdout.String(), "mcp-shellcmds 1.2.3\n"; got != want {
				t.Fatalf("stdout = %q, want %q", got, want)
			}
			if stderr.Len() != 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

func TestRunStartupLogsVersionAndExposesMCPVersion(t *testing.T) {
	origVersion := version
	t.Cleanup(func() { version = origVersion })
	version = "1.2.3"

	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	var gotHandler http.Handler

	code := run([]string{"--commands-dir", dir, "--host", "127.0.0.1", "--port", "9090"}, &stdout, &stderr, func(addr string, handler http.Handler) error {
		if addr != "127.0.0.1:9090" {
			t.Errorf("addr = %q, want %q", addr, "127.0.0.1:9090")
		}
		gotHandler = handler
		return nil
	})

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "mcp-shellcmds 1.2.3 listening on http://127.0.0.1:9090/mcp") {
		t.Fatalf("stderr = %q, want versioned startup log", stderr.String())
	}

	ts := httptest.NewServer(gotHandler)
	t.Cleanup(ts.Close)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0.1"}}}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()

	var body bytes.Buffer
	if _, err := body.ReadFrom(resp.Body); err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", resp.StatusCode, body.String())
	}
	if !strings.Contains(body.String(), `"version":"1.2.3"`) {
		t.Fatalf("initialize response = %q, want serverInfo version 1.2.3", body.String())
	}
}
