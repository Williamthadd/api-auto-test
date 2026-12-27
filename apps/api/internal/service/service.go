// Package service implements the application's use cases on top of the
// repository: authorization (roles), validation, transactions, secret
// encryption and audit logging. Every workspace-scoped method takes a
// domain.Actor resolved for that workspace.
package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository/dbtypes"
	"github.com/williamthadd/api-auto-test/apps/api/internal/secrets"
)

// Service is the application core.
type Service struct {
	store   *repository.Store
	keyring *secrets.Keyring
	limits  domain.Limits
	logger  *slog.Logger
	runs    *runDeps // set by EnableRuns
}

// New returns a Service.
func New(store *repository.Store, keyring *secrets.Keyring, limits domain.Limits, logger *slog.Logger) *Service {
	return &Service{store: store, keyring: keyring, limits: limits, logger: logger}
}

// Limits returns the configured input limits.
func (s *Service) Limits() domain.Limits { return s.limits }

// AAD purposes.
const (
	aadSecret       = "secret"
	aadDataset      = "dataset"
	aadAIConnection = "ai_connection"
)

// lookup maps "no rows" to a NotFoundError for entity.
func lookup(err error, entity string) error {
	if err == nil {
		return nil
	}
	if repository.IsNotFound(err) {
		return domain.NotFound(entity)
	}
	return fmt.Errorf("load %s: %w", entity, err)
}

// affected maps a zero-row update/delete to NotFound.
func affected(n int64, err error, entity string) error {
	if err != nil {
		return fmt.Errorf("write %s: %w", entity, err)
	}
	if n == 0 {
		return domain.NotFound(entity)
	}
	return nil
}

// uniqueName turns a duplicate-key error into a 409 with a friendly message.
func uniqueName(err error, entity, name string) error {
	if repository.IsDuplicateKey(err) {
		return domain.Conflict("a %s named %q already exists in this workspace", entity, name)
	}
	return err
}

func idString(id uint64) string { return strconv.FormatUint(id, 10) }

// audit records an action. meta must never contain secret values.
func (s *Service) audit(ctx context.Context, q *repository.Queries, a domain.Actor, action, entityType string, entityID uint64, meta map[string]any) error {
	var m dbtypes.NullJSON
	if len(meta) > 0 {
		b, err := json.Marshal(meta)
		if err != nil {
			return fmt.Errorf("audit meta: %w", err)
		}
		m = b
	}
	params := repository.InsertAuditLogParams{
		WorkspaceID: repository.SomeID(a.WorkspaceID),
		UserID:      repository.SomeID(a.UserID),
		Action:      action,
		EntityType:  sql.NullString{String: entityType, Valid: entityType != ""},
		Meta:        m,
		Ip:          sql.NullString{String: a.IP, Valid: a.IP != ""},
	}
	if a.WorkspaceID == 0 {
		params.WorkspaceID = sql.NullInt64{}
	}
	if entityID != 0 {
		params.EntityID = sql.NullString{String: idString(entityID), Valid: true}
	}
	if err := q.InsertAuditLog(ctx, params); err != nil {
		return fmt.Errorf("audit %s: %w", action, err)
	}
	return nil
}

// --- secrets (always inside the caller's transaction) -------------------

func (s *Service) createSecret(ctx context.Context, q *repository.Queries, workspaceID uint64, value string) (uint64, error) {
	sealed, err := s.keyring.Encrypt([]byte(value), secrets.AAD(aadSecret, workspaceID))
	if err != nil {
		return 0, err
	}
	res, err := q.CreateSecret(ctx, repository.CreateSecretParams{
		WorkspaceID: workspaceID, Ciphertext: sealed.Ciphertext, Nonce: sealed.Nonce, KeyVersion: sealed.KeyVersion,
	})
	if err != nil {
		return 0, fmt.Errorf("store secret: %w", err)
	}
	return repository.LastInsertID(res)
}

func (s *Service) updateSecret(ctx context.Context, q *repository.Queries, workspaceID, id uint64, value string) error {
	sealed, err := s.keyring.Encrypt([]byte(value), secrets.AAD(aadSecret, workspaceID))
	if err != nil {
		return err
	}
	n, err := q.UpdateSecret(ctx, repository.UpdateSecretParams{
		Ciphertext: sealed.Ciphertext, Nonce: sealed.Nonce, KeyVersion: sealed.KeyVersion, ID: id, WorkspaceID: workspaceID,
	})
	return affected(n, err, "secret")
}

func (s *Service) deleteSecrets(ctx context.Context, q *repository.Queries, workspaceID uint64, ids []uint64) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := q.DeleteSecrets(ctx, repository.DeleteSecretsParams{WorkspaceID: workspaceID, Ids: ids}); err != nil {
		return fmt.Errorf("delete secrets: %w", err)
	}
	return nil
}

// revealSecret decrypts a stored secret. It is used by the run pipeline only;
// no HTTP endpoint ever returns its result.
func (s *Service) revealSecret(ctx context.Context, q *repository.Queries, workspaceID, id uint64) (string, error) {
	row, err := q.GetSecret(ctx, repository.GetSecretParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		return "", lookup(err, "secret")
	}
	pt, err := s.keyring.Decrypt(secrets.Sealed{Ciphertext: row.Ciphertext, Nonce: row.Nonce, KeyVersion: row.KeyVersion},
		secrets.AAD(aadSecret, workspaceID))
	if err != nil {
		return "", fmt.Errorf("decrypt secret %d: %w", id, err)
	}
	return string(pt), nil
}
