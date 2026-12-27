package domain

import "time"

// AIProvider is a company whose AI models the chat panel can use.
type AIProvider string

// The providers of the chat panel.
const (
	AIClaude     AIProvider = "claude"
	AIChatGPT    AIProvider = "chatgpt" // with the person's ChatGPT plan
	AIOpenAI     AIProvider = "openai"  // with an API key
	AIOpenRouter AIProvider = "openrouter"
)

// How a provider is connected.
const (
	AIMethodKey   = "key"
	AIMethodLogin = "login"
)

// AIConnection is a user's key or login of a provider, without the credential.
type AIConnection struct {
	Provider    AIProvider `json:"provider"`
	Method      string     `json:"method"`
	Account     string     `json:"account"` // who is logged in, if the provider says so
	ConnectedAt time.Time  `json:"connectedAt"`
}

// AIChat is a conversation of one user in one workspace.
type AIChat struct {
	ID        uint64     `json:"id"`
	Title     string     `json:"title"`
	Provider  AIProvider `json:"provider"`
	Model     string     `json:"model"`
	Busy      bool       `json:"busy"` // the AI is answering
	Confirm   *AIConfirm `json:"confirm"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

// AIConfirm is a delete that the AI asked for and that waits for the person.
type AIConfirm struct {
	CallID string `json:"callId"`
	// Items is what would be deleted, from the database and not from the AI.
	Items []AIConfirmItem `json:"items"`
}

// AIConfirmItem is one request that would be deleted.
type AIConfirmItem struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Method string `json:"method"`
	URL    string `json:"url"`
}

// AIEntryKind says who an entry of a chat is from.
type AIEntryKind string

// Kinds of entries.
const (
	AIEntryUser      AIEntryKind = "user"
	AIEntryAssistant AIEntryKind = "assistant"
	AIEntryResult    AIEntryKind = "result" // what a tool call of the AI did
)

// Why an answer of the AI ended early.
const (
	AIStopPerson  = "stopped" // the person pressed Stop or closed the page
	AIStopLength  = "length"  // the answer was too long
	AIStopRefused = "refused" // the AI declined
	AIStopError   = "error"   // the provider had an error; Problem says which
	AIStopSteps   = "steps"   // too many steps or too much time for one task
)

// AIChatEntry is one entry of a chat as the person sees it. What only the AI
// needs (arguments and results of its calls) is not part of it.
type AIChatEntry struct {
	Seq       uint32      `json:"seq"`
	Kind      AIEntryKind `json:"kind"`
	Text      string      `json:"text"`
	CreatedAt time.Time   `json:"createdAt"`

	// Of the user.
	Open   *AIOpenItem `json:"open,omitempty"`   // what was open beside the chat
	Masked bool        `json:"masked,omitempty"` // a token in the message was replaced by a mark

	// Of the assistant.
	Notes   []string `json:"notes,omitempty"`   // what it said about its progress
	Stop    string   `json:"stop,omitempty"`    // why it ended early
	Problem string   `json:"problem,omitempty"` // what went wrong, for the person

	// Of a result.
	Tool       string    `json:"tool,omitempty"`
	Status     MCPStatus `json:"status,omitempty"`
	ActivityID uint64    `json:"activityId,omitempty"` // its entry on the AI activity page
}

// AIOpenItem is what the person has open: a request or an automation test.
type AIOpenItem struct {
	Type string `json:"type"` // "request" or "flow"
	ID   uint64 `json:"id"`
}
