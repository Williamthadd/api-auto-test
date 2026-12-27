package aichat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/mcpserver"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// Event is something that happens while the AI works. Exactly one field is set.
type Event struct {
	Entry   *domain.AIChatEntry `json:"entry,omitempty"`   // a new entry of the chat
	Text    string              `json:"text,omitempty"`    // more text of the next assistant entry
	Note    string              `json:"note,omitempty"`    // a note of the next assistant entry
	Tool    string              `json:"tool,omitempty"`    // a tool that starts to run
	Confirm *domain.AIConfirm   `json:"confirm,omitempty"` // the person has to confirm this
}

// skipped is why a call was not run, in words for the AI and for the person.
type skipped struct {
	ai, person string
	status     domain.MCPStatus
}

var (
	notKnown = skipped{"It is not known whether this was done, because the app was stopped. Look at what is saved before you do it again.",
		"The app was stopped, so it is not known whether this was done.", domain.MCPInterrupted}
	notAnswered = skipped{"Not done: the person did not answer the question whether to delete this, and wrote something else instead.",
		"Not deleted, because you wrote something else.", domain.MCPRefused}
	notStarted  = skipped{"Not done: it was never started.", "Not started.", domain.MCPRefused}
	notComplete = skipped{"Not done: your answer was cut off, so this call may be incomplete.", "Not done, because the answer was cut off.", domain.MCPRefused}
	notWanted   = skipped{"Not done: the person pressed Stop.", "Not done, because you stopped the AI.", domain.MCPRefused}
	notCalled   = skipped{"An internal error of the app. It is not known whether this was done; look at what is saved before you do it again.",
		"An internal error of the app. Its log has the details.", domain.MCPFailed}
)

// Turn is the AI working on one message or decision of the person. The chat is
// locked until Run has ended.
type Turn struct {
	e     *Engine
	who   Who
	chat  service.StoredAIChat
	setup setup
	first *domain.AIChatEntry // the person's message
	emit  func(Event)

	decided  string // the call that the person decided on
	approval mcpserver.Approval
}

// Send adds a message of the person. The caller has to run the turn it returns.
func (e *Engine) Send(ctx context.Context, w Who, id uint64, text string, open *domain.AIOpenItem) (*Turn, error) {
	text = strings.TrimSpace(text)
	var v domain.Validator
	v.Check(text != "" && utf8.RuneCountInString(text) <= maxMessage, "text", fmt.Sprintf("must have 1 to %d characters", maxMessage))
	if open != nil {
		v.Check(open.ID > 0 && (open.Type == "request" || open.Type == "flow"), "open", "must be a request or a flow with its id")
	}
	if err := v.Err(); err != nil {
		return nil, err
	}
	t, err := e.begin(ctx, w, id)
	if err != nil {
		return nil, err
	}
	err = t.settle(ctx)
	if err == nil {
		entry := domain.AIChatEntry{Kind: domain.AIEntryUser, Open: open}
		entry.Text, entry.Masked = mcpserver.HideCredentials(text)
		t.first, err = t.append(ctx, service.StoredAIEntry{AIChatEntry: entry})
	}
	if err != nil {
		t.end(ctx)
		return nil, err
	}
	return t, nil
}

// Decide answers the question whether to delete something. The caller has to run
// the turn it returns.
func (e *Engine) Decide(ctx context.Context, w Who, id uint64, callID string, approve bool) (*Turn, error) {
	t, err := e.begin(ctx, w, id)
	if err != nil {
		return nil, err
	}
	if t.chat.Confirm == nil || t.chat.Confirm.CallID != callID {
		t.end(ctx)
		return nil, domain.Conflict("this question has been answered already")
	}
	t.decided, t.approval = callID, mcpserver.Declined
	if approve {
		t.approval = mcpserver.Approved
	}
	if err := t.confirm(ctx, nil); err != nil {
		t.end(ctx)
		return nil, err
	}
	return t, nil
}

// begin locks and loads a chat.
func (e *Engine) begin(ctx context.Context, w Who, id uint64) (*Turn, error) {
	if err := e.store.LockAIChat(ctx, w.Actor, id); err != nil {
		return nil, err
	}
	t := &Turn{e: e, who: w, emit: func(Event) {}}
	t.chat.ID = id
	var err error
	if t.chat, err = e.store.GetAIChat(ctx, w.Actor, id); err == nil {
		if _, err = e.token(ctx, w.Actor.UserID, t.chat.Provider); err == nil {
			if err = json.Unmarshal(t.chat.Setup, &t.setup); err != nil {
				err = fmt.Errorf("decode setup of ai chat %d: %w", id, err)
			}
		}
	}
	if err != nil {
		t.chat.ID = id
		t.end(ctx)
		return nil, visible(err)
	}
	return t, nil
}

func (t *Turn) end(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := t.e.store.UnlockAIChat(ctx, t.who.Actor, t.chat.ID); err != nil {
		t.e.logger.WarnContext(ctx, "ai chat not unlocked; it frees itself", "chat_id", t.chat.ID, "error", err)
	}
}

func (t *Turn) append(ctx context.Context, entry service.StoredAIEntry) (*domain.AIChatEntry, error) {
	entry.Seq, entry.CreatedAt = 1, time.Now().UTC()
	if n := len(t.chat.Entries); n > 0 {
		entry.Seq = t.chat.Entries[n-1].Seq + 1
	}
	if err := t.e.store.AppendAIEntry(context.WithoutCancel(ctx), t.who.Actor, t.chat.ID, entry); err != nil {
		return nil, err
	}
	t.chat.Entries = append(t.chat.Entries, entry)
	shown := entry.AIChatEntry
	t.emit(Event{Entry: &shown})
	return &shown, nil
}

func (t *Turn) confirm(ctx context.Context, c *domain.AIConfirm) error {
	t.chat.Confirm = c
	return t.e.store.SetAIConfirm(context.WithoutCancel(ctx), t.who.Actor, t.chat.ID, c)
}

// openCalls returns the calls of the AI that have no result yet.
func (t *Turn) openCalls() []service.AIToolCall {
	answered := map[string]bool{}
	for i := len(t.chat.Entries) - 1; i >= 0; i-- {
		switch e := t.chat.Entries[i]; e.Kind {
		case domain.AIEntryResult:
			answered[e.CallID] = true
		case domain.AIEntryAssistant:
			var out []service.AIToolCall
			for _, c := range e.Calls {
				if !answered[c.ID] {
					out = append(out, c)
				}
			}
			return out
		default:
			return nil
		}
	}
	return nil
}

// settle gives every open call a result, before the person's next message.
func (t *Turn) settle(ctx context.Context) error {
	why := notKnown
	for _, c := range t.openCalls() {
		if t.chat.Confirm != nil && c.ID == t.chat.Confirm.CallID {
			why = notAnswered
		}
		if err := t.skip(ctx, c, why); err != nil {
			return err
		}
		why = notStarted
	}
	if t.chat.Confirm == nil {
		return nil
	}
	return t.confirm(ctx, nil)
}

// skip records that a call was not run.
func (t *Turn) skip(ctx context.Context, c service.AIToolCall, why skipped) error {
	_, err := t.append(ctx, service.StoredAIEntry{CallID: c.ID, Result: why.ai, Failed: true,
		AIChatEntry: domain.AIChatEntry{Kind: domain.AIEntryResult, Tool: c.Name, Status: why.status, Text: why.person}})
	return err
}

// Run lets the AI work until it has answered or needs the person. It stops when
// ctx ends, which is when the person presses Stop or closes the page.
func (t *Turn) Run(ctx context.Context, emit func(Event)) error {
	defer t.end(ctx)
	t.emit = emit
	if t.first != nil {
		emit(Event{Entry: t.first})
	}
	ctx, cancel := context.WithTimeout(ctx, maxTurn)
	defer cancel()
	defer context.AfterFunc(t.e.ctx, cancel)() //nolint:contextcheck // it also ends when the app stops
	go t.keep(ctx)

	for step := 0; ; step++ {
		waits, err := t.runCalls(ctx)
		if err != nil || waits {
			return err
		}
		if err := ctx.Err(); err != nil || step == maxSteps {
			return t.stopped(ctx, "")
		}
		again, err := t.ask(ctx, step)
		if err != nil || !again {
			return err
		}
	}
}

// keep renews the lock while the AI thinks.
func (t *Turn) keep(ctx context.Context) {
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := t.e.store.KeepAIChat(ctx, t.who.Actor, t.chat.ID); err != nil && ctx.Err() == nil {
				t.e.logger.WarnContext(ctx, "lock of ai chat not renewed", "chat_id", t.chat.ID, "error", err)
			}
		}
	}
}

// stopped records that the work ended before the AI was done.
func (t *Turn) stopped(ctx context.Context, text string) error {
	stop := domain.AIStopPerson
	if ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		stop = domain.AIStopSteps
	}
	_, err := t.append(ctx, service.StoredAIEntry{AIChatEntry: domain.AIChatEntry{Kind: domain.AIEntryAssistant, Text: text, Stop: stop}})
	return err
}

// runCalls runs the open calls in order. waits is true if one needs the person.
func (t *Turn) runCalls(ctx context.Context) (waits bool, err error) {
	for _, c := range t.openCalls() {
		if ctx.Err() != nil {
			if err := t.skip(ctx, c, notWanted); err != nil {
				return false, err
			}
			continue
		}
		t.emit(Event{Tool: c.Name})
		call := mcpserver.LocalCall{Caller: t.who.Caller, WorkspaceID: t.who.Actor.WorkspaceID, Model: t.chat.Model, Tool: c.Name, Args: c.Args}
		if c.ID == t.decided {
			call.Approval = t.approval
		}
		// A call that has started is finished, also when the person presses Stop.
		callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxCall)
		res, err := t.e.tools.Call(callCtx, call)
		cancel()
		if err != nil {
			t.e.logger.ErrorContext(ctx, "tool of the ai chat failed", "tool", c.Name, "error", err)
			if err := t.skip(ctx, c, notCalled); err != nil {
				return false, err
			}
			continue
		}
		if len(res.Ask) > 0 {
			ask := &domain.AIConfirm{CallID: c.ID, Items: res.Ask}
			if err := t.confirm(ctx, ask); err != nil {
				return false, err
			}
			t.emit(Event{Confirm: ask})
			return true, nil
		}
		if _, err := t.append(ctx, service.StoredAIEntry{CallID: c.ID, Result: short(res.Text), Failed: res.IsError,
			AIChatEntry: domain.AIChatEntry{Kind: domain.AIEntryResult, Tool: c.Name, Status: res.Status, ActivityID: res.ActivityID, Text: res.Summary}}); err != nil {
			return false, err
		}
	}
	return false, nil
}

func short(s string) string {
	if utf8.RuneCountInString(s) <= maxResult {
		return s
	}
	return string([]rune(s)[:maxResult]) + "… (cut off, because it is too long)"
}

// ask gets the next answer of the AI. again is true if it asked for tools.
func (t *Turn) ask(ctx context.Context, step int) (again bool, err error) {
	var text strings.Builder
	var notes []string
	on := func(e ai.Event) {
		text.WriteString(e.Text)
		if e.Note != "" {
			notes = append(notes, e.Note)
		}
		t.emit(Event{Text: e.Text, Note: e.Note})
	}
	var reply ai.Reply
	token, err := t.e.token(ctx, t.who.Actor.UserID, t.chat.Provider) // it can end while the AI works
	if err == nil {
		reply, err = t.e.clients[t.chat.Provider].Reply(ctx, token, ai.Request{Model: t.chat.Model, System: t.setup.System, Tools: t.setup.Tools, Messages: t.history()}, on)
	}
	if ctx.Err() != nil && err != nil {
		return false, t.stopped(ctx, text.String())
	}
	entry := service.StoredAIEntry{Native: string(reply.Native), AIChatEntry: domain.AIChatEntry{Kind: domain.AIEntryAssistant, Text: reply.Text, Notes: notes}}
	if err != nil {
		var problem *ai.Error
		var conflict *domain.ConflictError
		if errors.As(err, &conflict) {
			problem = &ai.Error{Message: "The provider was disconnected."}
		} else if !errors.As(err, &problem) {
			t.e.logger.ErrorContext(ctx, "ai provider failed", "provider", t.chat.Provider, "model", t.chat.Model, "error", err)
			problem = &ai.Error{Message: "The app could not talk to the AI because of an internal error; its log has the details."}
		}
		entry.Text, entry.Stop, entry.Problem = text.String(), domain.AIStopError, problem.Message
		_, err = t.append(ctx, entry)
		return false, err
	}
	switch {
	case reply.Stop == ai.StopRefused:
		// What it had started is not part of the conversation.
		entry.Stop, entry.Native, reply.Calls = domain.AIStopRefused, "", nil
	case reply.Stop == ai.StopLength:
		entry.Stop = domain.AIStopLength
	case step == 0 && reply.Text == "" && len(reply.Calls) == 0:
		entry.Stop, entry.Problem = domain.AIStopError, "The AI gave an empty answer. Try again."
	}
	for _, c := range reply.Calls {
		args := c.Args
		if !json.Valid(args) {
			args = nil // the tool then says what is missing
		}
		entry.Calls = append(entry.Calls, service.AIToolCall{ID: c.ID, Name: c.Name, Args: args})
	}
	if _, err := t.append(ctx, entry); err != nil {
		return false, err
	}
	if reply.Stop == ai.StopTools {
		return true, nil
	}
	for _, c := range entry.Calls {
		if err := t.skip(ctx, c, notComplete); err != nil {
			return false, err
		}
	}
	return false, nil
}

// history is the conversation for the provider. It has to be the same every time,
// only longer.
func (t *Turn) history() []ai.Message {
	var out []ai.Message
	for _, e := range t.chat.Entries {
		switch e.Kind {
		case domain.AIEntryUser:
			text := e.Text
			if e.Open != nil {
				text += fmt.Sprintf("\n\n(Open in the app: the %s with id %d)", map[string]string{"request": "request", "flow": "automation test"}[e.Open.Type], e.Open.ID)
			}
			out = append(out, ai.Message{User: text})
		case domain.AIEntryAssistant:
			switch {
			case e.Native != "":
				out = append(out, ai.Message{Native: json.RawMessage(e.Native)})
			case e.Stop != domain.AIStopRefused && strings.TrimSpace(e.Text) != "":
				out = append(out, ai.Message{Text: strings.TrimSpace(e.Text)})
			}
		case domain.AIEntryResult:
			res := ai.Result{CallID: e.CallID, Text: e.Result, IsError: e.Failed}
			if n := len(out); n > 0 && len(out[n-1].Results) > 0 {
				out[n-1].Results = append(out[n-1].Results, res)
			} else {
				out = append(out, ai.Message{Results: []ai.Result{res}})
			}
		}
	}
	return out
}
