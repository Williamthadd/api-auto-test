package worker

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/k6out"
	"github.com/williamthadd/api-auto-test/apps/api/internal/redact"
	"github.com/williamthadd/api-auto-test/apps/api/internal/runplan"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

func testWorker(t *testing.T) *Worker {
	t.Helper()
	engine, err := filepath.Abs("../../../../k6/engine")
	if err != nil {
		t.Fatal(err)
	}
	return New(Config{ID: "t", WorkDir: t.TempDir(), EngineDir: engine}, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func oneScript(script string) []hooksFile {
	return []hooksFile{{path: runplan.HooksFile, script: script}}
}

func TestPrepareDirWritesTheRunDirectory(t *testing.T) {
	w := testWorker(t)
	script := "// my hooks\nexport function beforeRequest(ctx) { return {}; }\n"
	dataset := []byte(`[{"n":1}]`)
	dir := filepath.Join(t.TempDir(), "run")
	if err := w.prepareDir(dir, runplan.Plan{Config: []byte(`{"version":1}`)}, oneScript(script), dataset); err != nil {
		t.Fatal(err)
	}

	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read(runplan.HooksFile); got != script {
		t.Errorf("hooks.js must be the user's script verbatim (line numbers), got %q", got)
	}
	if got := read(runplan.DatasetFile); got != string(dataset) {
		t.Errorf("dataset.json = %q", got)
	}
	if got := read(runplan.ConfigFile); got != `{"version":1}` {
		t.Errorf("config.json = %q", got)
	}
	// The engine, including the sandbox that must run before the user's code, is copied; its tests are not.
	for _, name := range []string{"main.js", "sandbox.js", "scripting.js", "protocols/rest.js"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("engine file %s missing: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "test")); err == nil {
		t.Error("engine tests were copied into the run directory")
	}
	// Run files are private to the worker user.
	for _, name := range []string{runplan.HooksFile, runplan.DatasetFile, runplan.ConfigFile} {
		if fi, err := os.Stat(filepath.Join(dir, name)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v (%v), want 0600", name, fi.Mode().Perm(), err)
		}
	}
}

func TestPrepareDirWritesAnEmptyModuleWithoutAScript(t *testing.T) {
	w := testWorker(t)
	for _, script := range []string{"", "  \n\t"} {
		dir := filepath.Join(t.TempDir(), "run")
		if err := w.prepareDir(dir, runplan.Plan{Config: []byte(`{}`)}, oneScript(script), nil); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, runplan.HooksFile))
		if !strings.Contains(string(b), "export {}") {
			t.Errorf("hooks.js = %q", b)
		}
		if _, err := os.Stat(filepath.Join(dir, runplan.DatasetFile)); err == nil {
			t.Error("a dataset file was written for a run without a dataset")
		}
	}
}

// The API checks scripts before queueing, but the worker does not trust stored
// data: an import of anything but a k6 built-in would make k6 fetch code.
func TestPrepareDirRefusesForbiddenScripts(t *testing.T) {
	w := testWorker(t)
	tests := []struct{ name, script, want string }{
		{"remote import", "import x from 'https://169.254.169.254/x.js';\n", "remote import"},
		{"file import", "import x from './main.js';\n", "not allowed"},
		{"syntax error", "export function setup() {\n  return ;;; }}\n", "line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "run")
			err := w.prepareDir(dir, runplan.Plan{Config: []byte(`{}`)}, oneScript(tt.script), nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
			if _, statErr := os.Stat(filepath.Join(dir, runplan.HooksFile)); statErr == nil {
				t.Error("the refused script was written to the run directory")
			}
		})
	}
}

func ev(kind string, iteration int, data any) k6out.DebugEvent {
	b, _ := json.Marshal(data)
	return k6out.DebugEvent{Type: kind, Iteration: iteration, Data: b}
}

func TestBuildDebugResultGroupsEventsByIteration(t *testing.T) {
	red := redact.New([]string{"s3cr3t-value"})
	events := []k6out.DebugEvent{
		ev("request", 0, map[string]any{"method": "POST", "url": "http://h/x?k=s3cr3t-value", "headers": map[string][]string{"Authorization": {"Bearer s3cr3t-value"}}, "body": `{"n":0}`}),
		ev("warning", 0, "dry run: not sent"),
		ev("request", 1, map[string]any{"method": "POST", "url": "http://h/x", "headers": map[string][]string{}, "body": `{"n":10}`}),
		ev("response", 1, map[string]any{"status": 200, "headers": map[string][]string{}, "body": "echo s3cr3t-value"}),
		ev("checks", 1, []domain.DebugCheck{{Name: "c", Passed: true}}),
		ev("auth", 1, map[string]any{"step": "login", "ok": true, "url": "http://h/login?p=s3cr3t-value"}),
		ev("error", 2, "beforeRequest: boom (hooks.js:3:5)"),
	}
	res := buildDebugResult(events, []k6out.ConsoleLine{{Message: "log with s3cr3t-value"}}, red, 1000, 1000)

	if len(res.Iterations) != 3 {
		t.Fatalf("iterations = %d", len(res.Iterations))
	}
	for i, it := range res.Iterations {
		if it.Iteration != i {
			t.Errorf("iteration %d numbered %d", i, it.Iteration)
		}
	}
	first, second, third := res.Iterations[0], res.Iterations[1], res.Iterations[2]
	if first.Request == nil || first.Response != nil || first.Request.Body != `{"n":0}` || len(first.Warnings) != 1 {
		t.Errorf("first = %+v", first)
	}
	if second.Response == nil || second.Response.Status != 200 || len(second.Checks) != 1 || len(second.Auth) != 1 {
		t.Errorf("second = %+v", second)
	}
	if third.Error == "" || third.Request != nil {
		t.Errorf("third = %+v", third)
	}
	// The result's own fields describe the last iteration.
	if res.Error != third.Error || res.Request != nil || res.Response != nil {
		t.Errorf("top level = error %q request %v response %v", res.Error, res.Request, res.Response)
	}
	// Everything is masked before it leaves the worker.
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "s3cr3t-value") {
		t.Errorf("a secret leaked into the debug result: %s", b)
	}
}

func TestBuildDebugResultWithoutEvents(t *testing.T) {
	res := buildDebugResult(nil, nil, redact.New(nil), 100, 100)
	if res.Iterations == nil || res.Auth == nil || res.Checks == nil || len(res.Iterations) != 0 {
		t.Errorf("empty result must still have empty lists, not null: %+v", res)
	}
	b, _ := json.Marshal(res)
	for _, field := range []string{`"iterations":[]`, `"auth":[]`, `"checks":[]`, `"logs":[]`, `"warnings":[]`} {
		if !strings.Contains(string(b), field) {
			t.Errorf("%s missing from %s", field, b)
		}
	}
}

func TestBuildDebugResultKeepsBinaryBodiesWhole(t *testing.T) {
	const raw = 3000 // bytes of a document; its base64 is 4000 characters
	encoded := strings.Repeat("QUFB", raw/3)
	response := func(encoding string, body string) domain.DebugResponse {
		events := []k6out.DebugEvent{ev("response", 0, map[string]any{
			"status": 200, "headers": map[string][]string{}, "body": body, "bodyBytes": raw,
			"bodyEncoding": encoding, "bodyMime": "application/pdf",
		})}
		res := buildDebugResult(events, nil, redact.New(nil), 256, raw) // raw bytes; base64 is 4000 chars
		return *res.Iterations[0].Response
	}

	// A text body keeps the text limit; a binary one the binary limit (base64 of maxBinary).
	if text := response("text", encoded); len(text.Body) != 256 || !text.BodyTruncated {
		t.Errorf("text body = %d bytes truncated %v, want cut at 256", len(text.Body), text.BodyTruncated)
	}
	bin := response("base64", encoded)
	if len(bin.Body) != len(encoded) || bin.BodyTruncated || bin.BodyMime != "application/pdf" || bin.BodyEncoding != "base64" {
		t.Errorf("binary body = %d bytes truncated %v mime %q", len(bin.Body), bin.BodyTruncated, bin.BodyMime)
	}
	if over := response("base64", encoded+"QUFB"); len(over.Body) != 4000 || !over.BodyTruncated {
		t.Errorf("binary body over the limit = %d bytes truncated %v", len(over.Body), over.BodyTruncated)
	}
}

func TestBase64Len(t *testing.T) {
	for n, want := range map[int]int{0: 0, 1: 4, 2: 4, 3: 4, 4: 8, 3000: 4000} {
		if got := base64Len(n); got != want {
			t.Errorf("base64Len(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestPrepareDirWritesOneScriptPerFlowStep(t *testing.T) {
	w := testWorker(t)
	script := "export function afterResponse(ctx) { ctx.setVar('a', 1); }\n"
	bad := "import x from './flow.js';\n"
	step := func(name string, s *string) domain.FlowRunStep {
		return domain.FlowRunStep{Request: domain.RequestSpec{Name: name, HooksScript: s}}
	}
	job := &service.RunJob{Kind: domain.RunKindFlow, Flow: &domain.FlowRunSnapshot{Steps: []domain.FlowRunStep{step("plain", nil), step("scripted", &script)}}}
	dir := filepath.Join(t.TempDir(), "run")
	if err := w.prepareDir(dir, runplan.Plan{Config: []byte(`{}`)}, hooksFiles(job), nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "step-1", "hooks.js")); err != nil || string(b) != script {
		t.Errorf("step-1/hooks.js = %q, %v", b, err)
	}
	for _, name := range []string{"step-0", runplan.HooksFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s was written although that step has no script", name)
		}
	}
	job.Flow.Steps = append(job.Flow.Steps, step("sneaky", &bad))
	if err := w.prepareDir(filepath.Join(t.TempDir(), "run"), runplan.Plan{}, hooksFiles(job), nil); err == nil || !strings.Contains(err.Error(), `"sneaky" was refused`) {
		t.Errorf("err = %v", err)
	}
}
