package service

import (
	"context"
	"fmt"

	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/secrets"
)

// RotationReport summarizes a key rotation pass.
type RotationReport struct {
	Secrets       int
	Datasets      int
	AIConnections int
}

// RotateKeys re-encrypts every secret, dataset and AI connection sealed with a key other
// than the current one, in batches. It is idempotent and safe to re-run after
// an interruption. Retire an old key only after a pass reports nothing left
// (CountSecretsByKeyVersion shows only the current version).
func (s *Service) RotateKeys(ctx context.Context, batch int) (RotationReport, error) {
	if batch <= 0 || batch > 1000 {
		batch = 200
	}
	var rep RotationReport
	cur := s.keyring.CurrentVersion()

	for after := uint64(0); ; {
		rows, err := s.store.ListSecretsNeedingRotation(ctx, repository.ListSecretsNeedingRotationParams{
			CurrentVersion: cur, AfterID: after, Limit: int32(batch), //nolint:gosec // bounded above
		})
		if err != nil {
			return rep, fmt.Errorf("list secrets: %w", err)
		}
		for _, r := range rows {
			after = r.ID
			out, changed, err := s.keyring.Rotate(secrets.Sealed{Ciphertext: r.Ciphertext, Nonce: r.Nonce, KeyVersion: r.KeyVersion},
				secrets.AAD(aadSecret, r.WorkspaceID))
			if err != nil {
				return rep, fmt.Errorf("rotate secret %d: %w", r.ID, err)
			}
			if !changed {
				continue
			}
			if _, err := s.store.UpdateSecret(ctx, repository.UpdateSecretParams{
				Ciphertext: out.Ciphertext, Nonce: out.Nonce, KeyVersion: out.KeyVersion, ID: r.ID, WorkspaceID: r.WorkspaceID,
			}); err != nil {
				return rep, fmt.Errorf("store rotated secret %d: %w", r.ID, err)
			}
			rep.Secrets++
		}
		if len(rows) < batch {
			break
		}
	}

	for after := uint64(0); ; {
		rows, err := s.store.ListDatasetContentsNeedingRotation(ctx, repository.ListDatasetContentsNeedingRotationParams{
			CurrentVersion: cur, AfterID: after, Limit: int32(batch), //nolint:gosec // bounded above
		})
		if err != nil {
			return rep, fmt.Errorf("list datasets: %w", err)
		}
		for _, r := range rows {
			after = r.DatasetID
			out, changed, err := s.keyring.Rotate(secrets.Sealed{Ciphertext: r.Ciphertext, Nonce: r.Nonce, KeyVersion: r.KeyVersion},
				secrets.AAD(aadDataset, r.WorkspaceID))
			if err != nil {
				return rep, fmt.Errorf("rotate dataset %d: %w", r.DatasetID, err)
			}
			if !changed {
				continue
			}
			if _, err := s.store.UpdateDatasetContent(ctx, repository.UpdateDatasetContentParams{
				Ciphertext: out.Ciphertext, Nonce: out.Nonce, KeyVersion: out.KeyVersion, DatasetID: r.DatasetID,
			}); err != nil {
				return rep, fmt.Errorf("store rotated dataset %d: %w", r.DatasetID, err)
			}
			rep.Datasets++
		}
		if len(rows) < batch {
			break
		}
	}

	for after := uint64(0); ; {
		rows, err := s.store.ListAIConnectionsNeedingRotation(ctx, repository.ListAIConnectionsNeedingRotationParams{
			CurrentVersion: cur, AfterID: after, Limit: int32(batch), //nolint:gosec // bounded above
		})
		if err != nil {
			return rep, fmt.Errorf("list ai connections: %w", err)
		}
		for _, r := range rows {
			after = r.ID
			out, changed, err := s.keyring.Rotate(secrets.Sealed{Ciphertext: r.Ciphertext, Nonce: r.Nonce, KeyVersion: r.KeyVersion},
				secrets.UserAAD(aadAIConnection, r.UserID))
			if err != nil {
				return rep, fmt.Errorf("rotate ai connection %d: %w", r.ID, err)
			}
			if !changed {
				continue
			}
			if _, err := s.store.UpdateAICredential(ctx, repository.UpdateAICredentialParams{
				Ciphertext: out.Ciphertext, Nonce: out.Nonce, KeyVersion: out.KeyVersion, ID: r.ID,
			}); err != nil {
				return rep, fmt.Errorf("store rotated ai connection %d: %w", r.ID, err)
			}
			rep.AIConnections++
		}
		if len(rows) < batch {
			break
		}
	}
	return rep, nil
}

// KeyVersionCounts returns how many secrets and AI connections use each key version.
func (s *Service) KeyVersionCounts(ctx context.Context) (map[uint16]int64, error) {
	rows, err := s.store.CountSecretsByKeyVersion(ctx)
	if err != nil {
		return nil, fmt.Errorf("count key versions: %w", err)
	}
	out := make(map[uint16]int64, len(rows))
	for _, r := range rows {
		out[r.KeyVersion] = r.N
	}
	connections, err := s.store.CountAIConnectionsByKeyVersion(ctx)
	if err != nil {
		return nil, fmt.Errorf("count key versions: %w", err)
	}
	for _, r := range connections {
		out[r.KeyVersion] += r.N
	}
	return out, nil
}
