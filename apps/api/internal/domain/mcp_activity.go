package domain

import "time"

// MCPAction is what a tool of the MCP server does.
type MCPAction string

// Actions of MCP tools.
const (
	MCPRead    MCPAction = "read"
	MCPCreate  MCPAction = "create"
	MCPUpdate  MCPAction = "update"
	MCPDelete  MCPAction = "delete"
	MCPUnknown MCPAction = "unknown" // a tool that does not exist
)

// MCPStatus is how a tool call ended.
type MCPStatus string

// Outcomes of MCP tool calls.
const (
	MCPStarted   MCPStatus = "started"   // still running
	MCPDone      MCPStatus = "done"      // read or changed what it was asked to
	MCPUnchanged MCPStatus = "unchanged" // a change that changed nothing: a preview, or everything exists already
	MCPRefused   MCPStatus = "refused"   // the app said no; nothing was changed
	MCPFailed    MCPStatus = "failed"    // an internal error
	// MCPInterrupted is a call that never ended, for example because the app
	// was stopped. It is never stored: old started calls are shown as this.
	MCPInterrupted MCPStatus = "interrupted"
)

// MCPActivity is one tool call of an AI through the MCP server. Its texts are
// masked: they never hold a credential.
type MCPActivity struct {
	ID         uint64             `json:"id"`
	UserID     *uint64            `json:"userId"`
	Tool       string             `json:"tool"`
	Action     MCPAction          `json:"action"`
	Status     MCPStatus          `json:"status"`
	Summary    string             `json:"summary"`
	Client     string             `json:"client"` // what the AI tool calls itself; can be empty
	DurationMs *int64             `json:"durationMs"`
	CreatedAt  time.Time          `json:"createdAt"`
	Detail     *MCPActivityDetail `json:"detail,omitempty"` // only when one activity is read
}

// MCPActivityDetail is what exactly a call read or changed.
type MCPActivityDetail struct {
	Error    string    `json:"error,omitempty"` // why it was refused, as the AI was told
	Items    []MCPItem `json:"items,omitempty"`
	Warnings []string  `json:"warnings,omitempty"`
	// Shortened is true when values were left out because there were too many.
	Shortened bool `json:"shortened,omitempty"`
}

// MCPItemOutcome is what a call did with one item.
type MCPItemOutcome string

// Outcomes for one item of a call.
const (
	MCPItemRead       MCPItemOutcome = "read"
	MCPItemCreated    MCPItemOutcome = "created"
	MCPItemWouldBeNew MCPItemOutcome = "preview" // would be created without the preview flag
	MCPItemSkipped    MCPItemOutcome = "skipped" // exists already
	MCPItemUpdated    MCPItemOutcome = "updated"
	MCPItemDeleted    MCPItemOutcome = "deleted"
)

// MCPItem is one request, collection or automation test of a call, as it was at
// that time.
type MCPItem struct {
	Type    string         `json:"type"`         // "request", "collection" or "flow"
	ID      uint64         `json:"id,omitempty"` // of the existing one, if it was skipped
	Name    string         `json:"name"`
	Method  string         `json:"method,omitempty"`
	URL     string         `json:"url,omitempty"`
	Outcome MCPItemOutcome `json:"outcome"`
	Reason  string         `json:"reason,omitempty"` // why it was skipped
	Changes []MCPChange    `json:"changes,omitempty"`
}

// MCPChange is one field of a request before and after a call. A created
// request has no before, a deleted one no after.
type MCPChange struct {
	Field  string `json:"field"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// Hidden is true when the part that differs is not shown: it is a
	// credential, or in the part of a long text that was left out.
	Hidden bool `json:"hidden,omitempty"`
}
