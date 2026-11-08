package domain

// ScriptIssue is a problem found in a hooks script, positioned in the user's own
// file (hooks.js is stored and run verbatim, so line numbers match the editor).
type ScriptIssue struct {
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
}

// ScriptValidation is the result of checking a hooks script.
type ScriptValidation struct {
	Valid  bool          `json:"valid"`
	Issues []ScriptIssue `json:"issues"`
}
