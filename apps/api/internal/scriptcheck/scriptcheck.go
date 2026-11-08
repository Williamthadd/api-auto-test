// Package scriptcheck validates a user's hooks.js without running it.
//
// It parses the script with esbuild's JavaScript parser (the same family k6
// uses to compile modules) to report syntax errors with line numbers, and
// lists every import the script makes so the policy below can be enforced:
//
//   - only a short list of k6 built-in modules may be imported. Anything else,
//     above all https:// URLs, would make k6 download and run code at start-up
//     through its module loader, which is not covered by --blacklist-ip, and
//     modules such as k6/experimental/fs or k6/browser reach the file system
//     or launch processes;
//   - require() and import() calls are rejected (the engine's sandbox also
//     disables require/open at run time, for calls the parser cannot see).
//
// No user code is executed. Imports are recorded by a resolve plugin that marks
// every path external, so the check never touches the file system or network.
package scriptcheck

import (
	"fmt"
	"slices"
	"strings"

	"github.com/evanw/esbuild/pkg/api"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// AllowedModules are the k6 modules a hooks script may import.
var AllowedModules = []string{
	"k6", "k6/crypto", "k6/data", "k6/encoding", "k6/execution", "k6/html", "k6/http", "k6/metrics",
	"k6/timers", "k6/ws", "k6/websockets", "k6/experimental/websockets",
}

// maxIssues bounds how many problems one check reports.
const maxIssues = 10

type found struct {
	path string
	kind api.ResolveKind
}

// Check returns the problems in script (none when it is acceptable).
func Check(script string) []domain.ScriptIssue {
	var imports []found
	res := api.Build(api.BuildOptions{
		Stdin:    &api.StdinOptions{Contents: script, Loader: api.LoaderJS, Sourcefile: "hooks.js"},
		Bundle:   true,
		Write:    false,
		Format:   api.FormatESModule,
		Platform: api.PlatformNeutral,
		LogLevel: api.LogLevelSilent,
		Plugins: []api.Plugin{{
			Name: "record-imports",
			Setup: func(b api.PluginBuild) {
				b.OnResolve(api.OnResolveOptions{Filter: ".*"}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
					imports = append(imports, found{path: args.Path, kind: args.Kind})
					return api.OnResolveResult{Path: args.Path, External: true}, nil
				})
			},
		}},
	})

	var issues []domain.ScriptIssue
	for _, e := range res.Errors {
		issue := domain.ScriptIssue{Message: e.Text}
		if e.Location != nil {
			issue.Line, issue.Column = e.Location.Line, e.Location.Column+1
		}
		issues = append(issues, issue)
	}
	if len(issues) == 0 {
		for _, imp := range imports {
			if msg := policyViolation(imp); msg != "" {
				line, col := locate(script, imp.path)
				issues = append(issues, domain.ScriptIssue{Line: line, Column: col, Message: msg})
			}
		}
	}
	if len(issues) > maxIssues {
		issues = issues[:maxIssues]
	}
	return issues
}

func policyViolation(imp found) string {
	switch imp.kind {
	case api.ResolveJSRequireCall, api.ResolveJSRequireResolve:
		return fmt.Sprintf("require(%q) is not available; use import with a k6 module", imp.path)
	case api.ResolveJSDynamicImport:
		return fmt.Sprintf("import(%q) is not available; use a static import of a k6 module", imp.path)
	}
	if slices.Contains(AllowedModules, imp.path) {
		return ""
	}
	if strings.Contains(imp.path, "://") {
		return fmt.Sprintf("remote import %q is not allowed: scripts may only import k6 built-in modules (%s)", imp.path, allowedList())
	}
	return fmt.Sprintf("import %q is not allowed: scripts may only import k6 built-in modules (%s)", imp.path, allowedList())
}

func allowedList() string { return strings.Join(AllowedModules, ", ") }

// locate finds the first quoted occurrence of spec in script for reporting.
// The decision to reject came from the parser; this only positions the message.
func locate(script, spec string) (line, col int) {
	for _, q := range []string{`"`, `'`, "`"} {
		if i := strings.Index(script, q+spec+q); i >= 0 {
			line = 1 + strings.Count(script[:i], "\n")
			col = i - strings.LastIndex(script[:i], "\n") // 1-based, at the opening quote
			return line, col
		}
	}
	return 1, 1
}
