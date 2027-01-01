package shellcmds_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/galets/mcp-shellcmds/internal/shellcmds"
)

func TestEnvAllowlistIsolation(t *testing.T) {
	t.Setenv("SECRET_TOKEN", "super-secret-value")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "aws-secret")
	t.Setenv("LANG", "C.UTF-8")
	t.Setenv("USER", "testuser")
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("LC_ALL", "")

	dir := t.TempDir()
	writeExecutable(t, dir, "dump-env", "#!/bin/sh\nenv\n")

	session, _ := startTestClient(t, dir)
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "dump-env",
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected IsError=false, got true: %s", firstText(t, res))
	}

	env := make(map[string]string)
	for _, line := range strings.Split(firstText(t, res), "\n") {
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		env[k] = v
	}

	for _, forbidden := range []string{"SECRET_TOKEN", "AWS_SECRET_ACCESS_KEY"} {
		if v, ok := env[forbidden]; ok {
			t.Errorf("forbidden env var %s leaked into command with value %q", forbidden, v)
		}
	}
	if got := env["LANG"]; got != "C.UTF-8" {
		t.Errorf("LANG = %q, want %q", got, "C.UTF-8")
	}
	if got := env["USER"]; got != "testuser" {
		t.Errorf("USER = %q, want %q", got, "testuser")
	}
	if _, ok := env["PATH"]; !ok {
		t.Errorf("expected PATH to be forwarded from server env")
	}
	if _, ok := env["TMPDIR"]; !ok {
		t.Errorf("expected TMPDIR to be forwarded from server env")
	}
}

func TestTimeoutCancellationReturnsCapturedOutput(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, dir, "slow", "#!/bin/sh\necho before-timeout\nsleep 5\necho after-timeout\n")
	writeFile(t, dir, "slow.yaml", "timeout: 200ms\n", 0o644)

	session, _ := startTestClient(t, dir)
	start := time.Now()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "slow",
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %v (want << 5s)", elapsed)
	}
	if !res.IsError {
		t.Fatalf("expected IsError=true on timeout, got false: %s", firstText(t, res))
	}

	out := firstText(t, res)
	if !strings.Contains(out, "before-timeout") {
		t.Errorf("expected captured output before timeout, got:\n%s", out)
	}
	if strings.Contains(out, "after-timeout") {
		t.Errorf("command continued past timeout, got:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "timed out") {
		t.Errorf("expected clear timeout message, got:\n%s", out)
	}
}

func TestDefaultTimeoutTermination(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{
			name: "spec-less command",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "slow-default", "#!/bin/sh\necho before-default-timeout\nsleep 5\necho after-default-timeout\n")
			},
		},
		{
			name: "specced command without timeout",
			setup: func(t *testing.T, dir string) {
				writeExecutable(t, dir, "slow-default", "#!/bin/sh\necho before-default-timeout\nsleep 5\necho after-default-timeout\n")
				writeFile(t, dir, "slow-default.yaml", "description: Command without timeout\n", 0o644)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)

			session, _ := startTestClient(t, dir, shellcmds.WithDefaultTimeout(200*time.Millisecond))
			start := time.Now()
			res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "slow-default",
			})
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			if elapsed > 2*time.Second {
				t.Fatalf("default timeout took too long: %v (want << 5s)", elapsed)
			}
			if !res.IsError {
				t.Fatalf("expected IsError=true on default timeout, got false: %s", firstText(t, res))
			}

			out := firstText(t, res)
			if !strings.Contains(out, "before-default-timeout") {
				t.Errorf("expected captured output before timeout, got:\n%s", out)
			}
			if strings.Contains(out, "after-default-timeout") {
				t.Errorf("command continued past default timeout, got:\n%s", out)
			}
			if !strings.Contains(strings.ToLower(out), "timed out") {
				t.Errorf("expected clear timeout message, got:\n%s", out)
			}
		})
	}
}

func TestStdinLimitRejectsBeforeExecution(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran.marker")
	writeExecutable(t, dir, "consume", "#!/bin/sh\ntouch \""+marker+"\"\nwc -c\n")

	session, _ := startTestClient(t, dir)

	const oneMiB = 1048576
	// Over limit must be rejected without running the command.
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "consume",
		Arguments: map[string]any{
			"stdin": strings.Repeat("a", oneMiB+1),
		},
	})
	if err != nil {
		t.Fatalf("CallTool (over limit): %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected IsError=true for stdin > 1 MiB, got false: %s", firstText(t, res))
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("command must not execute when stdin exceeds 1 MiB (marker stat err=%v)", err)
	}

	// Exactly 1 MiB must succeed.
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "consume",
		Arguments: map[string]any{
			"stdin": strings.Repeat("b", oneMiB),
		},
	})
	if err != nil {
		t.Fatalf("CallTool (at limit): %v", err)
	}
	if res.IsError {
		t.Fatalf("expected IsError=false for stdin == 1 MiB, got true: %s", firstText(t, res))
	}
	if got := strings.TrimSpace(firstText(t, res)); got != "1048576" {
		t.Errorf("wc -c = %q, want %q", got, "1048576")
	}
}

func TestOutputTruncationAtOneMiB(t *testing.T) {
	dir := t.TempDir()
	// Emit 1048576 bytes via stdout + 64 bytes via stderr so merged output exceeds 1 MiB.
	writeExecutable(t, dir, "emit", `#!/bin/sh
head -c "$1" /dev/zero | tr '\0' 'x'
if [ "$2" -gt 0 ]; then
  head -c "$2" /dev/zero | tr '\0' 'e' >&2
fi
`)

	session, _ := startTestClient(t, dir)

	const oneMiB = 1048576
	const marker = "\n[output truncated at 1048576 bytes]"

	// Exceeding limit: merged stdout + stderr > 1 MiB.
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "emit",
		Arguments: map[string]any{
			"args": []string{"1048576", "64"},
		},
	})
	if err != nil {
		t.Fatalf("CallTool (over limit): %v", err)
	}
	if res.IsError {
		t.Fatalf("expected IsError=false, got true: %s", firstText(t, res))
	}

	got := firstText(t, res)
	want := strings.Repeat("x", oneMiB) + marker
	if len(got) != len(want) || got != want {
		t.Fatalf("truncated output mismatch: len(got)=%d, len(want)=%d, suffix=%q",
			len(got), len(want), got[max(0, len(got)-64):])
	}

	// Exactly 1 MiB must not be truncated.
	res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "emit",
		Arguments: map[string]any{
			"args": []string{"1048576", "0"},
		},
	})
	if err != nil {
		t.Fatalf("CallTool (at limit): %v", err)
	}
	if res.IsError {
		t.Fatalf("expected IsError=false, got true: %s", firstText(t, res))
	}

	got = firstText(t, res)
	if len(got) != oneMiB {
		t.Fatalf("exact 1 MiB output len = %d, want %d", len(got), oneMiB)
	}
	if strings.Contains(got, "truncated") {
		t.Fatalf("exact 1 MiB output must not contain truncation marker")
	}
}
