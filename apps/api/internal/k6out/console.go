package k6out

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"time"
)

// ConsoleLine is one entry of k6's --console-output file (log format json).
type ConsoleLine struct {
	Level   string
	Message string
	Time    time.Time
}

// DebugEvent is a structured line emitted by the engine in debug mode
// (console.log(DebugPrefix + JSON)).
type DebugEvent struct {
	Type string `json:"type"`
	// Iteration is the 0-based iteration of a multi-iteration debug run.
	Iteration int             `json:"iteration"`
	Data      json.RawMessage `json:"data"`
}

// maxLineBytes bounds a single console line. A debug event carries a binary
// response as base64 on one line: up to 8 MiB raw (MAX_DEBUG_BINARY_BYTES) is
// about 11 MiB encoded, so the bound leaves room for the JSON around it.
const maxLineBytes = 16 << 20

// ReadConsole parses console output. Lines starting with debugPrefix are
// returned as debug events; everything else as log lines.
func ReadConsole(r io.Reader, debugPrefix string) (logs []ConsoleLine, debug []DebugEvent, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var raw struct {
			Level string    `json:"level"`
			Msg   string    `json:"msg"`
			Time  time.Time `json:"time"`
		}
		if json.Unmarshal(line, &raw) != nil {
			// Not JSON (e.g. a plain-format line): keep it verbatim.
			logs = append(logs, ConsoleLine{Level: "info", Message: string(line)})
			continue
		}
		if rest, ok := strings.CutPrefix(raw.Msg, debugPrefix); ok {
			var ev DebugEvent
			if json.Unmarshal([]byte(rest), &ev) == nil && ev.Type != "" {
				debug = append(debug, ev)
				continue
			}
		}
		lvl := raw.Level
		if lvl == "" {
			lvl = "info"
		}
		logs = append(logs, ConsoleLine{Level: lvl, Message: raw.Msg, Time: raw.Time})
	}
	return logs, debug, sc.Err()
}

// StderrError extracts the most useful error message from k6's stderr
// (JSON log lines): the last error-level message, else the last line.
func StderrError(stderr string) string {
	var last, lastErr string
	for line := range strings.SplitSeq(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		last = line
		var raw struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
			Err   string `json:"error"`
		}
		if json.Unmarshal([]byte(line), &raw) == nil {
			msg := raw.Msg
			if raw.Err != "" {
				msg += ": " + raw.Err
			}
			last = msg
			if raw.Level == "error" || raw.Level == "fatal" {
				lastErr = msg
			}
		}
	}
	if lastErr != "" {
		return lastErr
	}
	return last
}
