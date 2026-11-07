package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/repository"
	"github.com/williamthadd/api-auto-test/apps/api/internal/secrets"
)

func toDataset(d repository.Dataset) (domain.Dataset, error) {
	out := domain.Dataset{ID: d.ID, Name: d.Name, Format: domain.DatasetFormat(d.Format), RowCount: d.RowCount,
		SizeBytes: d.SizeBytes, SHA256: d.Sha256, CreatedBy: repository.IDPtr(d.CreatedBy), CreatedAt: d.CreatedAt}
	if err := json.Unmarshal(d.ColumnNames, &out.Columns); err != nil {
		return domain.Dataset{}, fmt.Errorf("decode dataset columns %d: %w", d.ID, err)
	}
	return out, nil
}

// ListDatasets returns dataset metadata (never content).
func (s *Service) ListDatasets(ctx context.Context, a domain.Actor) ([]domain.Dataset, error) {
	rows, err := s.store.ListDatasets(ctx, a.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("list datasets: %w", err)
	}
	out := make([]domain.Dataset, 0, len(rows))
	for _, r := range rows {
		d, err := toDataset(r)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// GetDataset returns dataset metadata.
func (s *Service) GetDataset(ctx context.Context, a domain.Actor, id uint64) (domain.Dataset, error) {
	row, err := s.store.GetDataset(ctx, repository.GetDatasetParams{ID: id, WorkspaceID: a.WorkspaceID})
	if err != nil {
		return domain.Dataset{}, lookup(err, "dataset")
	}
	return toDataset(row)
}

// DatasetUpload is an uploaded file.
type DatasetUpload struct {
	Name     string
	Format   string // optional: csv | json; otherwise from FileName / content
	FileName string
	Data     []byte
}

// UploadDataset validates, encrypts and stores a dataset (editor).
func (s *Service) UploadDataset(ctx context.Context, a domain.Actor, up DatasetUpload) (domain.Dataset, error) {
	if err := a.Require(domain.RoleEditor); err != nil {
		return domain.Dataset{}, err
	}
	up.Name = strings.TrimSpace(up.Name)
	if up.Name == "" {
		up.Name = strings.TrimSpace(up.FileName)
	}
	var v domain.Validator
	domain.ValidateName(&v, "name", up.Name)
	v.Check(len(up.Data) <= s.limits.MaxDatasetBytes, "file", fmt.Sprintf("must be at most %d bytes", s.limits.MaxDatasetBytes))
	if err := v.Err(); err != nil {
		return domain.Dataset{}, err
	}
	format, err := domain.DetectDatasetFormat(up.Format, up.FileName, up.Data)
	if err != nil {
		return domain.Dataset{}, err
	}
	parsed, err := domain.ParseDataset(format, up.Data)
	if err != nil {
		return domain.Dataset{}, err
	}
	cols, err := json.Marshal(parsed.Columns)
	if err != nil {
		return domain.Dataset{}, fmt.Errorf("encode columns: %w", err)
	}
	sum := sha256.Sum256(up.Data)

	var id uint64
	err = s.store.Tx(ctx, func(q *repository.Queries) error {
		res, err := q.CreateDataset(ctx, repository.CreateDatasetParams{
			WorkspaceID: a.WorkspaceID, Name: up.Name, Format: repository.DatasetsFormat(format),
			RowCount: uint32(parsed.Rows), ColumnNames: cols, SizeBytes: uint32(len(up.Data)), //nolint:gosec // bounded by MaxDatasetBytes
			Sha256: hex.EncodeToString(sum[:]), CreatedBy: repository.SomeID(a.UserID),
		})
		if err != nil {
			return uniqueName(err, "dataset", up.Name)
		}
		if id, err = repository.LastInsertID(res); err != nil {
			return err
		}
		sealed, err := s.keyring.Encrypt(up.Data, secrets.AAD(aadDataset, a.WorkspaceID))
		if err != nil {
			return err
		}
		if err := q.CreateDatasetContent(ctx, repository.CreateDatasetContentParams{
			DatasetID: id, Ciphertext: sealed.Ciphertext, Nonce: sealed.Nonce, KeyVersion: sealed.KeyVersion,
		}); err != nil {
			return fmt.Errorf("store dataset content: %w", err)
		}
		return s.audit(ctx, q, a, domain.AuditDatasetUpload, "dataset", id,
			map[string]any{"name": up.Name, "rows": parsed.Rows, "sizeBytes": len(up.Data)})
	})
	if err != nil {
		return domain.Dataset{}, err
	}
	return s.GetDataset(ctx, a, id)
}

// DatasetContent decrypts a dataset file (preview and the run pipeline).
func (s *Service) DatasetContent(ctx context.Context, workspaceID, id uint64) ([]byte, error) {
	row, err := s.store.GetDatasetContent(ctx, repository.GetDatasetContentParams{DatasetID: id, WorkspaceID: workspaceID})
	if err != nil {
		return nil, lookup(err, "dataset")
	}
	data, err := s.keyring.Decrypt(secrets.Sealed{Ciphertext: row.Ciphertext, Nonce: row.Nonce, KeyVersion: row.KeyVersion},
		secrets.AAD(aadDataset, workspaceID))
	if err != nil {
		return nil, fmt.Errorf("decrypt dataset %d: %w", id, err)
	}
	return data, nil
}

// PreviewDataset returns the first rows of a dataset.
func (s *Service) PreviewDataset(ctx context.Context, a domain.Actor, id uint64, limit int) (domain.DatasetPreview, error) {
	meta, err := s.GetDataset(ctx, a, id)
	if err != nil {
		return domain.DatasetPreview{}, err
	}
	if limit <= 0 || limit > domain.MaxPreviewRows {
		limit = 20
	}
	data, err := s.DatasetContent(ctx, a.WorkspaceID, id)
	if err != nil {
		return domain.DatasetPreview{}, err
	}
	p, err := domain.PreviewDataset(meta.Format, data, limit)
	if err != nil {
		return domain.DatasetPreview{}, err
	}
	p.TotalRows = meta.RowCount
	return p, nil
}

// DeleteDataset deletes a dataset (editor). Runs referencing it keep running
// history; their dataset link becomes NULL.
func (s *Service) DeleteDataset(ctx context.Context, a domain.Actor, id uint64) error {
	if err := a.Require(domain.RoleEditor); err != nil {
		return err
	}
	return s.store.Tx(ctx, func(q *repository.Queries) error {
		d, err := q.GetDataset(ctx, repository.GetDatasetParams{ID: id, WorkspaceID: a.WorkspaceID})
		if err != nil {
			return lookup(err, "dataset")
		}
		n, err := q.DeleteDataset(ctx, repository.DeleteDatasetParams{ID: id, WorkspaceID: a.WorkspaceID})
		if err := affected(n, err, "dataset"); err != nil {
			return err
		}
		return s.audit(ctx, q, a, domain.AuditDatasetDelete, "dataset", id, map[string]any{"name": d.Name})
	})
}
