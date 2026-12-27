// Package aichat runs the AI chat of the app: it passes the conversation to the
// chosen provider (internal/ai) and runs the tools the AI asks for. The tools are
// those of the MCP server (internal/mcpserver), so the AI can save and change
// requests and automation tests but can never send or run one. Nothing is deleted
// before the person has confirmed it.
package aichat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/williamthadd/api-auto-test/apps/api/internal/ai"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/mcpserver"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

const (
	maxSteps    = 40               // answers of the AI for one message
	maxTurn     = 15 * time.Minute // time for one message
	maxCall     = time.Minute      // time for one tool call
	maxMessage  = 32_000           // characters the person can write at once
	maxResult   = 300_000          // characters of one result for the AI
	maxTitle    = 80
	keepAlive   = time.Minute // how often the lock of a chat is renewed
	maxKeyBytes = 1000
)

// Store is where connections and chats are kept (service.Service).
type Store interface {
	AIConnections(ctx context.Context, userID uint64) ([]domain.AIConnection, error)
	SaveAIConnection(ctx context.Context, userID uint64, ip string, c domain.AIConnection, credential []byte) error
	AICredential(ctx context.Context, userID uint64, p domain.AIProvider) ([]byte, error)
	RenewAICredential(ctx context.Context, userID uint64, p domain.AIProvider, credential []byte) error
	DeleteAIConnection(ctx context.Context, userID uint64, ip string, p domain.AIProvider) error
	AIRegistration(ctx context.Context, userID uint64, p domain.AIProvider) (service.AIRegistration, error)
	SaveAIRegistration(ctx context.Context, userID uint64, p domain.AIProvider, r service.AIRegistration) error

	CreateAIChat(ctx context.Context, a domain.Actor, c service.StoredAIChat) (uint64, error)
	ListAIChats(ctx context.Context, a domain.Actor) ([]domain.AIChat, error)
	GetAIChat(ctx context.Context, a domain.Actor, id uint64) (service.StoredAIChat, error)
	DeleteAIChat(ctx context.Context, a domain.Actor, id uint64) error
	LockAIChat(ctx context.Context, a domain.Actor, id uint64) error
	KeepAIChat(ctx context.Context, a domain.Actor, id uint64) error
	UnlockAIChat(ctx context.Context, a domain.Actor, id uint64) error
	AppendAIEntry(ctx context.Context, a domain.Actor, chatID uint64, e service.StoredAIEntry) error
	SetAIConfirm(ctx context.Context, a domain.Actor, chatID uint64, c *domain.AIConfirm) error
}

// Engine runs the chats.
type Engine struct {
	store   Store
	tools   *mcpserver.Local
	clients map[domain.AIProvider]ai.Client
	logger  *slog.Logger
	ctx     context.Context // ends when the app stops
	stop    context.CancelFunc

	logins   logins
	renewing sync.Mutex // a login can only be renewed once at a time
}

// New returns an Engine for the given providers.
func New(store Store, tools *mcpserver.Local, clients map[domain.AIProvider]ai.Client, logger *slog.Logger) *Engine {
	ctx, stop := context.WithCancel(context.Background())
	return &Engine{store: store, tools: tools, clients: clients, logger: logger, ctx: ctx, stop: stop}
}

// Stop ends all answers that are being written.
func (e *Engine) Stop() { e.stop() }

// --- providers ----------------------------------------------------------

// Provider is a provider the person can choose.
type Provider struct {
	ID         domain.AIProvider    `json:"id"`
	Name       string               `json:"name"`
	Methods    []string             `json:"methods"` // how it can be connected
	Connection *domain.AIConnection `json:"connection"`
	// Account is who was logged in last, if a login is remembered.
	Account string `json:"account"`
	// Login is the login that was started last, until it has worked.
	Login *LoginState `json:"login"`
}

var providers = []Provider{
	{ID: domain.AIClaude, Name: "Claude", Methods: []string{domain.AIMethodKey}},
	{ID: domain.AIChatGPT, Name: "ChatGPT", Methods: []string{domain.AIMethodLogin}},
	{ID: domain.AIOpenAI, Name: "OpenAI", Methods: []string{domain.AIMethodKey}},
	{ID: domain.AIOpenRouter, Name: "OpenRouter", Methods: []string{domain.AIMethodLogin, domain.AIMethodKey}},
}

// Providers lists the providers, with the user's connections.
func (e *Engine) Providers(ctx context.Context, userID uint64) ([]Provider, error) {
	connections, err := e.store.AIConnections(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []Provider
	for _, p := range providers {
		if _, ok := e.clients[p.ID]; !ok {
			continue
		}
		for _, c := range connections {
			if c.Provider == p.ID {
				p.Connection = &c
			}
		}
		if p.ID == domain.AIChatGPT && p.Connection == nil {
			r, err := e.store.AIRegistration(ctx, userID, p.ID)
			if err != nil {
				return nil, err
			}
			p.Account = r.Account
		}
		p.Login = e.logins.state(userID, p.ID)
		out = append(out, p)
	}
	return out, nil
}

func (e *Engine) client(p domain.AIProvider) (ai.Client, error) {
	c, ok := e.clients[p]
	if !ok {
		return nil, domain.NotFound("provider")
	}
	return c, nil
}

// credential is what is stored, encrypted, of a connection.
type credential struct {
	Key   string      `json:"key,omitempty"`
	Login *ai.Session `json:"login,omitempty"`
}

// ConnectKey checks an API key with the provider and stores it.
func (e *Engine) ConnectKey(ctx context.Context, user domain.User, ip string, p domain.AIProvider, key string) error {
	client, err := e.client(p)
	if err != nil {
		return err
	}
	if !hasMethod(p, domain.AIMethodKey) {
		return domain.Invalid("key", "is not possible here; log in instead")
	}
	key = strings.TrimSpace(key)
	if key == "" || len(key) > maxKeyBytes || strings.ContainsFunc(key, func(r rune) bool { return r > unicode.MaxASCII || !unicode.IsGraphic(r) || r == ' ' }) {
		return domain.Invalid("key", "is not an API key")
	}
	if _, err := client.Models(ctx, key); err != nil {
		var problem *ai.Error
		if errors.As(err, &problem) && problem.Kind == ai.KeyRejected {
			return domain.Invalid("key", "was not accepted by the provider")
		}
		return visible(err)
	}
	b, err := json.Marshal(credential{Key: key})
	if err != nil {
		return fmt.Errorf("encode credential: %w", err)
	}
	if err := e.store.SaveAIConnection(ctx, user.ID, ip, domain.AIConnection{Provider: p, Method: domain.AIMethodKey}, b); err != nil {
		return err
	}
	e.logins.drop(user.ID, p)
	return nil
}

func hasMethod(id domain.AIProvider, method string) bool {
	return slices.ContainsFunc(providers, func(p Provider) bool { return p.ID == id && slices.Contains(p.Methods, method) })
}

// Disconnect forgets the key or login of a provider. ended is false if the provider
// could not be told that the person has logged out.
func (e *Engine) Disconnect(ctx context.Context, user domain.User, ip string, p domain.AIProvider) (ended bool, err error) {
	e.renewing.Lock() // a renewed login would be stored again
	defer e.renewing.Unlock()
	ended = true
	client, _ := e.client(p)
	if login, ok := client.(ai.Login); ok {
		if c, err := e.credential(ctx, user.ID, p); err == nil && c.Login != nil {
			ctx, cancel := context.WithTimeout(ctx, endTime)
			defer cancel()
			if err := login.End(ctx, *c.Login); err != nil {
				e.logger.WarnContext(ctx, "not logged out at the ai provider", "provider", p, "error", err)
				ended = false
			}
		}
	}
	return ended, e.store.DeleteAIConnection(context.WithoutCancel(ctx), user.ID, ip, p)
}

// Models lists the models of a connected provider.
func (e *Engine) Models(ctx context.Context, userID uint64, p domain.AIProvider) ([]ai.Model, error) {
	client, err := e.client(p)
	if err != nil {
		return nil, err
	}
	token, err := e.token(ctx, userID, p)
	if err != nil {
		return nil, visible(err)
	}
	models, err := client.Models(ctx, token)
	return models, visible(err)
}

func (e *Engine) credential(ctx context.Context, userID uint64, p domain.AIProvider) (credential, error) {
	b, err := e.store.AICredential(ctx, userID, p)
	if errors.Is(err, domain.ErrNotFound) {
		return credential{}, domain.Conflict("this provider is not connected; connect it first")
	}
	if err != nil {
		return credential{}, err
	}
	var c credential
	if err := json.Unmarshal(b, &c); err != nil {
		return credential{}, errors.New("the stored credential of an ai provider cannot be read") // the error could quote it
	}
	return c, nil
}

// visible turns an error of a provider into one that the person gets to see.
func visible(err error) error {
	var problem *ai.Error
	if errors.As(err, &problem) {
		return &domain.UnavailableError{Code: "ai_" + string(problem.Kind), Message: problem.Message}
	}
	return err
}

// --- chats --------------------------------------------------------------

// setup is what every request of a chat begins with. It is stored with the chat
// and never changes.
type setup struct {
	System string    `json:"system"`
	Tools  []ai.Tool `json:"tools"`
}

const systemPrompt = `You are the assistant in the side panel of Bichon Test, an app to write API requests, automation tests and load tests. The person sees your answers next to their requests. You do what they ask with your tools, in the workspace they have open.

%s

About this chat:
- Answer in the language of the person, in a few short sentences of plain Markdown. The person sees a card for every change you make, with the values before and after, so do not repeat them.
- Do what was asked right away. Ask a question first only if you cannot tell which request is meant, or if a value is missing that only the person knows.
- When something is to be deleted, call delete_requests directly. The app then shows the person what would be deleted and asks them to confirm, so do not ask yourself. If they say no, leave it.
- "This request" or "this test" is the one that is open in the app; its id is at the end of the message.
- If the person asks you to send a request or run a test, say that only they can do that, with the Send or Run button.
- When you created an automation test, say in one sentence which values you guessed, if any, and that the person has to run it.
- You cannot see files, websites, or the code of a project. The person can paste text here.
- [[hidden]] in a message of the person is a password or token that the app did not pass on to you. Suggest an auth profile or a secret variable of an environment for it.`

// Who is the person in a workspace.
type Who struct {
	Caller mcpserver.Caller
	Actor  domain.Actor
}

// Create starts a chat with a model.
func (e *Engine) Create(ctx context.Context, w Who, p domain.AIProvider, model, title string) (Chat, error) {
	var v domain.Validator
	_, err := e.client(p)
	v.Check(err == nil, "provider", "is not a provider")
	v.Check(model != "" && len(model) <= 200 && !strings.ContainsFunc(model, unicode.IsSpace), "model", "is not a model")
	if err := v.Err(); err != nil {
		return Chat{}, err
	}
	if _, err := e.token(ctx, w.Actor.UserID, p); err != nil {
		return Chat{}, visible(err)
	}
	instructions, tools, err := e.tools.Describe(ctx)
	if err != nil {
		return Chat{}, err
	}
	s := setup{System: fmt.Sprintf(systemPrompt, instructions)}
	for _, t := range tools {
		s.Tools = append(s.Tools, ai.Tool(t))
	}
	b, err := json.Marshal(s)
	if err != nil {
		return Chat{}, fmt.Errorf("encode ai chat setup: %w", err)
	}
	title, _ = mcpserver.HideCredentials(strings.Join(strings.Fields(title), " "))
	if utf8.RuneCountInString(title) > maxTitle {
		title = string([]rune(title)[:maxTitle-1]) + "…"
	}
	if title == "" {
		title = "New chat"
	}
	id, err := e.store.CreateAIChat(ctx, w.Actor, service.StoredAIChat{AIChat: domain.AIChat{Title: title, Provider: p, Model: model}, Setup: b})
	if err != nil {
		return Chat{}, err
	}
	return e.Get(ctx, w, id)
}

// Chat is a chat as the person sees it.
type Chat struct {
	domain.AIChat
	Entries []domain.AIChatEntry `json:"entries"`
}

// List returns the person's chats in the workspace, newest first.
func (e *Engine) List(ctx context.Context, w Who) ([]domain.AIChat, error) {
	return e.store.ListAIChats(ctx, w.Actor)
}

// Get returns a chat with its entries.
func (e *Engine) Get(ctx context.Context, w Who, id uint64) (Chat, error) {
	c, err := e.store.GetAIChat(ctx, w.Actor, id)
	if err != nil {
		return Chat{}, err
	}
	out := Chat{AIChat: c.AIChat, Entries: make([]domain.AIChatEntry, len(c.Entries))}
	for i, entry := range c.Entries {
		out.Entries[i] = entry.AIChatEntry
	}
	return out, nil
}

// Delete deletes a chat. What the AI did stays, and stays in the activity log.
func (e *Engine) Delete(ctx context.Context, w Who, id uint64) error {
	return e.store.DeleteAIChat(ctx, w.Actor, id)
}
