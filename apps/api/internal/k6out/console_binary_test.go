package k6out

import (
	"encoding/json"
	"strings"
	"testing"
)

// A debug event carries a binary response on one console line. At the largest allowed size
// (MAX_DEBUG_BINARY_BYTES, 8 MiB raw) that is about 11 MiB of base64, and it must not be lost.
func TestReadConsoleKeepsAMaximalBinaryEvent(t *testing.T) {
	const rawBytes = 8 << 20
	encoded := strings.Repeat("QUFB", (4*((rawBytes+2)/3))/4)
	data, err := json.Marshal(map[string]any{"status": 200, "bodyEncoding": "base64", "body": encoded})
	if err != nil {
		t.Fatal(err)
	}
	event := `{"type":"response","iteration":0,"data":` + string(data) + `}`
	// k6's JSON log format wraps the engine's line as the message of one log entry.
	line, err := json.Marshal(map[string]string{"level": "info", "msg": DebugPrefixForTest + event, "time": "2026-01-01T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}

	logs, debug, err := ReadConsole(strings.NewReader(string(line)+"\n"), DebugPrefixForTest)
	if err != nil {
		t.Fatalf("the line was refused: %v", err)
	}
	if len(logs) != 0 || len(debug) != 1 || debug[0].Type != "response" {
		t.Fatalf("logs %d debug %+v", len(logs), debug)
	}
}

// DebugPrefixForTest is the engine's debug prefix (k6/engine/debug.js), as the worker passes it.
const DebugPrefixForTest = "__AAT_DEBUG__ "
