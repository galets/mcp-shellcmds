#!/usr/bin/env bash
set -euo pipefail

BIN="${1:-./dist/mcp-shellcmds}"
EXPECTED_VERSION="${2:-$(cat VERSION)}"
COMMANDS_DIR="${3:-./examples/commands}"

if [[ ! -x "$BIN" ]]; then
  echo "e2e-smoke: binary not found or not executable: $BIN" >&2
  exit 1
fi

# 1. Verify --version embeds the expected VERSION.
ACTUAL_VERSION="$("$BIN" --version)"
EXPECTED_LINE="mcp-shellcmds ${EXPECTED_VERSION}"
if [[ "$ACTUAL_VERSION" != "$EXPECTED_LINE" ]]; then
  echo "e2e-smoke: expected version '$EXPECTED_LINE', got '$ACTUAL_VERSION'" >&2
  exit 1
fi
echo "e2e-smoke: --version OK ($ACTUAL_VERSION)"

# 2. Pick a free local port and start the server against COMMANDS_DIR.
PORT="$(python3 -c '
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
')"

LOG_FILE="$(mktemp)"
SERVER_PID=""
cleanup() {
  if [[ -n "$SERVER_PID" ]] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -f "$LOG_FILE"
}
trap cleanup EXIT

"$BIN" --host 127.0.0.1 --port "$PORT" --commands-dir "$COMMANDS_DIR" >"$LOG_FILE" 2>&1 &
SERVER_PID=$!

# 3. Wait for the server to accept TCP connections.
python3 - "$PORT" <<'EOF'
import socket, sys, time
port = int(sys.argv[1])
deadline = time.time() + 10
while time.time() < deadline:
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=0.5):
            sys.exit(0)
    except OSError:
        time.sleep(0.1)
print(f"e2e-smoke: server did not start listening on 127.0.0.1:{port}", file=sys.stderr)
sys.exit(1)
EOF

# 4. Run Streamable HTTP MCP handshake, tools/list, and tools/call checks.
python3 - "$PORT" "$EXPECTED_VERSION" <<'EOF'
import json
import sys
import urllib.request

port = int(sys.argv[1])
expected_version = sys.argv[2]
url = f"http://127.0.0.1:{port}/mcp"

def parse_mcp_body(raw: str, content_type: str):
    if "text/event-stream" in content_type:
        events = []
        for line in raw.splitlines():
            if line.startswith("data:"):
                data = line[len("data:"):].strip()
                if data:
                    events.append(json.loads(data))
        if not events:
            raise AssertionError(f"Empty SSE response: {raw!r}")
        return events[-1]
    return json.loads(raw)

def mcp_post(payload: dict, session_id: str | None = None):
    headers = {
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
    }
    if session_id:
        headers["Mcp-Session-Id"] = session_id
    req = urllib.request.Request(
        url,
        data=json.dumps(payload).encode("utf-8"),
        headers=headers,
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=10) as resp:
        raw = resp.read().decode("utf-8")
        ct = resp.headers.get("Content-Type", "")
        sid = resp.headers.get("Mcp-Session-Id") or session_id
        if not raw.strip():
            return None, sid
        return parse_mcp_body(raw, ct), sid

def assert_tool_text(name: str, arguments: dict, expected_substring: str, session_id: str, req_id: int):
    resp, _ = mcp_post({
        "jsonrpc": "2.0",
        "id": req_id,
        "method": "tools/call",
        "params": {"name": name, "arguments": arguments},
    }, session_id=session_id)
    assert "error" not in resp, f"tools/call {name} RPC error: {resp}"
    result = resp["result"]
    assert not result.get("isError", False), f"tools/call {name} returned isError: {result}"
    text = "".join(c.get("text", "") for c in result.get("content", []))
    assert expected_substring in text, f"tools/call {name}: expected {expected_substring!r} in {text!r}"
    print(f"e2e-smoke: tools/call {name} OK")

# Initialize
init_resp, session_id = mcp_post({
    "jsonrpc": "2.0",
    "id": 1,
    "method": "initialize",
    "params": {
        "protocolVersion": "2025-03-26",
        "capabilities": {},
        "clientInfo": {"name": "e2e-smoke", "version": "1.0.0"},
    },
})
assert "error" not in init_resp, f"initialize RPC error: {init_resp}"
server_info = init_resp["result"]["serverInfo"]
assert server_info["name"] == "mcp-shellcmds", f"unexpected server name: {server_info}"
assert server_info["version"] == expected_version, f"unexpected server version: {server_info}"
print(f"e2e-smoke: initialize OK (serverInfo={server_info})")

# Initialized notification
mcp_post({
    "jsonrpc": "2.0",
    "method": "notifications/initialized",
}, session_id=session_id)

# List tools
list_resp, _ = mcp_post({
    "jsonrpc": "2.0",
    "id": 2,
    "method": "tools/list",
    "params": {},
}, session_id=session_id)
assert "error" not in list_resp, f"tools/list RPC error: {list_resp}"
tool_names = sorted(t["name"] for t in list_resp["result"]["tools"])
expected_tools = ["read-config", "restart-service", "write-config"]
assert tool_names == expected_tools, f"expected tools {expected_tools}, got {tool_names}"
print(f"e2e-smoke: tools/list OK ({tool_names})")

# Call each example tool
assert_tool_text(
    "read-config",
    {"args": ["staging"]},
    "profile=staging\nlog_level=info",
    session_id,
    3,
)
assert_tool_text(
    "write-config",
    {"target": "staging", "stdin": "hello world"},
    "wrote 11 bytes to staging",
    session_id,
    4,
)
assert_tool_text(
    "restart-service",
    {"service": "api", "force": True},
    "restarting service=api force=true",
    session_id,
    5,
)
EOF

echo "e2e-smoke: ALL CHECKS PASSED"
