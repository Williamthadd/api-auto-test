package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/secrets"
)

// The storage of the AI chat panel (internal/aichat). Connections belong to a
// user. A chat belongs to a user in a workspace; other members do not see it.

// maxChatLock is how long a chat stays busy after the last sign of life.
const maxChatLock = 3 * time.Minute

// --- connections --------------------------------------------------------

// AIConnections lists the providers a user is connected to, without credentials.
func (s *Service) AIConnections(ctx context.Context, userID uint64) ([]domain.AIConnection, error) {
	rows, err := s.store.ListAIConnections(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list ai connections: %w", err)
	}
	out := make([]domain.AIConnection, len(rows))
	for i, r := range rows {
		out[i] = domain.AIConnection{Provider: domain.AIProvider(r.Provider), Method: string(r.Method), Account: r.Account, ConnectedAt: r.UpdatedAt}
	}
	return out, nil
}

// SaveAIConnection stores the credential of a provider and replaces an older one.
func (s *Service) SaveAIConnection(ctx context.Context, userID uint64, ip string, c domain.AIConnection, credential []byte) error {
	sealed, err := s.keyring.Encrypt(credential, secrets.UserAAD(aadAIConnection, userID))
	if err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := q.SaveAIConnection(ctx, repository.SaveAIConnectionParams{UserID: userID, Provider: string(c.Provider),
			Method: repository.AiConnectionsMethod(c.Method), Account: c.Account, Ciphertext: sealed.Ciphertext, Nonce: sealed.Nonce, KeyVersion: sealed.KeyVersion}); err != nil {
			return fmt.Errorf("store ai connection: %w", err)
		}
		return s.audit(ctx, q, domain.Actor{UserID: userID, IP: ip}, domain.AuditAIConnectionSave, "ai_connection", 0,
			map[string]any{"provider": c.Provider, "method": c.Method})
	})
}

// AICredential decrypts the credential of a provider. Only the chat uses it, to
// call that provider; it is never returned to anyone.
func (s *Service) AICredential(ctx context.Context, userID uint64, p domain.AIProvider) ([]byte, error) {
	row, err := s.store.GetAIConnection(ctx, repository.GetAIConnectionParams{UserID: userID, Provider: string(p)})
	if err != nil {
		return nil, lookup(err, "connection")
	}
	out, err := s.keyring.Decrypt(secrets.Sealed{Ciphertext: row.Ciphertext, Nonce: row.Nonce, KeyVersion: row.KeyVersion}, secrets.UserAAD(aadAIConnection, userID))
	if err != nil {
		return nil, fmt.Errorf("decrypt ai connection %d: %w", row.ID, err)
	}
	return out, nil
}

// RenewAICredential replaces the credential of a login that goes on. It is no
// change of the user, so it is not audited.
func (s *Service) RenewAICredential(ctx context.Context, userID uint64, p domain.AIProvider, credential []byte) error {
	sealed, err := s.keyring.Encrypt(credential, secrets.UserAAD(aadAIConnection, userID))
	if err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		row, err := q.GetAIConnection(ctx, repository.GetAIConnectionParams{UserID: userID, Provider: string(p)})
		if err != nil {
			return lookup(err, "connection")
		}
		n, err := q.UpdateAICredential(ctx, repository.UpdateAICredentialParams{Ciphertext: sealed.Ciphertext, Nonce: sealed.Nonce, KeyVersion: sealed.KeyVersion, ID: row.ID})
		return affected(n, err, "connection")
	})
}

// AIRegistration is how a provider knows this app, which is no credential.
type AIRegistration struct {
	HostID   string
	ClientID string // empty before the first login
	Subject  string
	Account  string
}

// AIRegistration returns the registration of the app for a user, and creates its
// host id the first time.
func (s *Service) AIRegistration(ctx context.Context, userID uint64, p domain.AIProvider) (AIRegistration, error) {
	key := repository.GetAIRegistrationParams{UserID: userID, Provider: string(p)}
	r, err := s.store.GetAIRegistration(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		if err = s.store.CreateAIRegistration(ctx, repository.CreateAIRegistrationParams{UserID: userID, Provider: string(p), HostID: "urn:uuid:" + newUUID()}); err == nil {
			r, err = s.store.GetAIRegistration(ctx, key)
		}
	}
	if err != nil {
		return AIRegistration{}, fmt.Errorf("registration at ai provider: %w", err)
	}
	return AIRegistration(r), nil
}

// SaveAIRegistration keeps what the provider answered to a login. The host id stays.
func (s *Service) SaveAIRegistration(ctx context.Context, userID uint64, p domain.AIProvider, r AIRegistration) error {
	if err := s.store.SaveAIRegistration(ctx, repository.SaveAIRegistrationParams{ClientID: r.ClientID, Subject: r.Subject, Account: r.Account,
		UserID: userID, Provider: string(p)}); err != nil {
		return fmt.Errorf("store registration at ai provider: %w", err)
	}
	return nil
}

// newUUID returns a random UUID (version 4).
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // it never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// DeleteAIConnection forgets the credential of a provider.
func (s *Service) DeleteAIConnection(ctx context.Context, userID uint64, ip string, p domain.AIProvider) error {
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		n, err := q.DeleteAIConnection(ctx, repository.DeleteAIConnectionParams{UserID: userID, Provider: string(p)})
		if err := affected(n, err, "connection"); err != nil {
			return err
		}
		return s.audit(ctx, q, domain.Actor{UserID: userID, IP: ip}, domain.AuditAIConnectionDelete, "ai_connection", 0, map[string]any{"provider": p})
	})
}

// --- chats --------------------------------------------------------------

// StoredAIChat is a chat with what the person does not see.
type StoredAIChat struct {
	domain.AIChat
	Setup   json.RawMessage
	Entries []StoredAIEntry
}

// StoredAIEntry is an entry with what only the AI needs.
type StoredAIEntry struct {
	domain.AIChatEntry
	Calls  []AIToolCall `json:"calls,omitempty"`  // of the assistant
	CallID string       `json:"callId,omitempty"` // the call a result belongs to
	Result string       `json:"result,omitempty"` // what the AI was told
	Failed bool         `json:"failed,omitempty"` // whether that is an error
	Native string       `json:"-"`                // the answer as the provider sent it
}

// AIToolCall is a call of a tool by the AI.
type AIToolCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// CreateAIChat stores a new, empty chat.
func (s *Service) CreateAIChat(ctx context.Context, a domain.Actor, c StoredAIChat) (uint64, error) {
	id, err := s.store.CreateAIChat(ctx, repository.CreateAIChatParams{WorkspaceID: a.WorkspaceID, UserID: a.UserID,
		Title: c.Title, Provider: string(c.Provider), Model: c.Model, Setup: string(c.Setup)})
	if err != nil {
		return 0, fmt.Errorf("create ai chat: %w", err)
	}
	return uint64(id), nil //nolint:gosec // an AUTO_INCREMENT id
}

// ListAIChats returns the newest chats of the actor in the workspace.
func (s *Service) ListAIChats(ctx context.Context, a domain.Actor) ([]domain.AIChat, error) {
	rows, err := s.store.ListAIChats(ctx, repository.ListAIChatsParams{WorkspaceID: a.WorkspaceID, UserID: a.UserID})
	if err != nil {
		return nil, fmt.Errorf("list ai chats: %w", err)
	}
	out := make([]domain.AIChat, len(rows))
	for i, r := range rows {
		out[i] = domain.AIChat{ID: r.ID, Title: r.Title, Provider: domain.AIProvider(r.Provider), Model: r.Model, Busy: busy(r.BusyUntil), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return out, nil
}

func busy(until sql.NullTime) bool { return until.Valid && until.Time.After(time.Now()) }

// GetAIChat loads a chat of the actor with all its entries.
func (s *Service) GetAIChat(ctx context.Context, a domain.Actor, id uint64) (StoredAIChat, error) {
	r, err := s.store.GetAIChat(ctx, repository.GetAIChatParams{ID: id, WorkspaceID: a.WorkspaceID, UserID: a.UserID})
	if err != nil {
		return StoredAIChat{}, lookup(err, "chat")
	}
	out := StoredAIChat{Setup: json.RawMessage(r.Setup), AIChat: domain.AIChat{ID: r.ID, Title: r.Title, Provider: domain.AIProvider(r.Provider),
		Model: r.Model, Busy: busy(r.BusyUntil), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}}
	if r.Confirm.Valid {
		if err := json.Unmarshal([]byte(r.Confirm.String), &out.Confirm); err != nil {
			return StoredAIChat{}, fmt.Errorf("decode confirm of ai chat %d: %w", id, err)
		}
	}
	rows, err := s.store.ListAIChatEntries(ctx, repository.ListAIChatEntriesParams{ChatID: id, WorkspaceID: a.WorkspaceID, UserID: a.UserID})
	if err != nil {
		return StoredAIChat{}, fmt.Errorf("list ai chat entries: %w", err)
	}
	out.Entries = make([]StoredAIEntry, len(rows))
	for i, e := range rows {
		if err := json.Unmarshal([]byte(e.Content), &out.Entries[i]); err != nil {
			return StoredAIChat{}, fmt.Errorf("decode entry %d of ai chat %d: %w", e.Seq, id, err)
		}
		out.Entries[i].Seq, out.Entries[i].Kind, out.Entries[i].CreatedAt = e.Seq, domain.AIEntryKind(e.Kind), e.CreatedAt
		out.Entries[i].Native = e.Native.String
	}
	return out, nil
}

// DeleteAIChat deletes a chat of the actor, unless the AI is answering in it.
func (s *Service) DeleteAIChat(ctx context.Context, a domain.Actor, id uint64) error {
	n, err := s.store.DeleteAIChat(ctx, repository.DeleteAIChatParams{ID: id, WorkspaceID: a.WorkspaceID, UserID: a.UserID, Now: nullTime(time.Now())})
	if err != nil {
		return fmt.Errorf("delete ai chat: %w", err)
	}
	if n == 0 {
		return s.chatBusyOrGone(ctx, a, id)
	}
	return nil
}

// LockAIChat makes a chat busy, so that only one answer is written at a time.
func (s *Service) LockAIChat(ctx context.Context, a domain.Actor, id uint64) error {
	now := time.Now()
	n, err := s.store.LockAIChat(ctx, repository.LockAIChatParams{Until: nullTime(now.Add(maxChatLock)), ID: id, WorkspaceID: a.WorkspaceID, UserID: a.UserID, Now: nullTime(now)})
	if err != nil {
		return fmt.Errorf("lock ai chat: %w", err)
	}
	if n == 0 {
		return s.chatBusyOrGone(ctx, a, id)
	}
	return nil
}

func (s *Service) chatBusyOrGone(ctx context.Context, a domain.Actor, id uint64) error {
	if _, err := s.store.GetAIChat(ctx, repository.GetAIChatParams{ID: id, WorkspaceID: a.WorkspaceID, UserID: a.UserID}); err != nil {
		return lookup(err, "chat")
	}
	return domain.Conflict("the AI is still answering in this chat")
}

// KeepAIChat renews the lock of a chat.
func (s *Service) KeepAIChat(ctx context.Context, a domain.Actor, id uint64) error {
	return s.keepAIChat(ctx, s.store.Queries, a, id)
}

func (s *Service) keepAIChat(ctx context.Context, q *repository.Queries, a domain.Actor, id uint64) error {
	n, err := q.ExtendAIChat(ctx, repository.ExtendAIChatParams{Until: nullTime(time.Now().Add(maxChatLock)), ID: id, WorkspaceID: a.WorkspaceID, UserID: a.UserID})
	return affected(n, err, "chat")
}

// UnlockAIChat ends an answer.
func (s *Service) UnlockAIChat(ctx context.Context, a domain.Actor, id uint64) error {
	if err := s.store.UnlockAIChat(ctx, repository.UnlockAIChatParams{ID: id, WorkspaceID: a.WorkspaceID, UserID: a.UserID}); err != nil {
		return fmt.Errorf("unlock ai chat: %w", err)
	}
	return nil
}

// AppendAIEntry adds an entry to a locked chat and renews the lock.
func (s *Service) AppendAIEntry(ctx context.Context, a domain.Actor, chatID uint64, e StoredAIEntry) error {
	content, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode ai chat entry: %w", err)
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		if err := s.keepAIChat(ctx, q, a, chatID); err != nil {
			return err
		}
		if err := q.InsertAIChatEntry(ctx, repository.InsertAIChatEntryParams{ChatID: chatID, Seq: e.Seq, Kind: repository.AiChatEntriesKind(e.Kind),
			Content: string(content), Native: sql.NullString{String: e.Native, Valid: e.Native != ""}}); err != nil {
			return fmt.Errorf("store ai chat entry: %w", err)
		}
		return nil
	})
}

// SetAIConfirm stores the delete that waits for the person; nil: nothing waits.
func (s *Service) SetAIConfirm(ctx context.Context, a domain.Actor, chatID uint64, c *domain.AIConfirm) error {
	p := repository.SetAIChatConfirmParams{ID: chatID, WorkspaceID: a.WorkspaceID, UserID: a.UserID}
	if c != nil {
		b, err := json.Marshal(c)
		if err != nil {
			return fmt.Errorf("encode ai confirm: %w", err)
		}
		p.Confirm = sql.NullString{String: string(b), Valid: true}
	}
	if err := s.store.SetAIChatConfirm(ctx, p); err != nil {
		return fmt.Errorf("store ai confirm: %w", err)
	}
	return nil
}

func nullTime(t time.Time) sql.NullTime { return sql.NullTime{Time: t.UTC(), Valid: true} }
