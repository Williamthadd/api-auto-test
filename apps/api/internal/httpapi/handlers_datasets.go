package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

func (h *api) listDatasets(c *gin.Context) (int, any, error) {
	d, err := h.svc.ListDatasets(c.Request.Context(), actorFrom(c))
	return http.StatusOK, list(d), err
}

func (h *api) getDataset(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	d, err := h.svc.GetDataset(c.Request.Context(), actorFrom(c), id)
	return http.StatusOK, d, err
}

func (h *api) previewDataset(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	limit, ok := queryInt(c, "limit")
	if !ok {
		return 0, nil, handledError{}
	}
	p, err := h.svc.PreviewDataset(c.Request.Context(), actorFrom(c), id, limit)
	return http.StatusOK, p, err
}

func (h *api) deleteDataset(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.svc.DeleteDataset(c.Request.Context(), actorFrom(c), id)
}

// uploadDataset accepts multipart/form-data with parts "file" (required),
// "name" and "format" (optional). The file is streamed with a hard cap.
func (h *api) uploadDataset(c *gin.Context) (int, any, error) {
	if c.ContentType() != "multipart/form-data" {
		return 0, nil, &requestError{status: http.StatusUnsupportedMediaType, code: "unsupported_media_type", msg: "Content-Type must be multipart/form-data"}
	}
	mr, err := c.Request.MultipartReader()
	if err != nil {
		return 0, nil, badRequest("invalid multipart body")
	}
	maxBytes := h.svc.Limits().MaxDatasetBytes
	var up service.DatasetUpload
	seenFile := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return 0, nil, err
			}
			return 0, nil, badRequest("invalid multipart body")
		}
		switch part.FormName() {
		case "file":
			if seenFile {
				return 0, nil, badRequest("only one file may be uploaded")
			}
			seenFile = true
			up.FileName = part.FileName()
			data, err := io.ReadAll(io.LimitReader(part, int64(maxBytes)+1))
			if err != nil {
				return 0, nil, err
			}
			if len(data) > maxBytes {
				return 0, nil, domain.Invalid("file", "must be at most %d bytes", maxBytes)
			}
			up.Data = data
		case "name", "format":
			val, err := io.ReadAll(io.LimitReader(part, 1024))
			if err != nil {
				return 0, nil, err
			}
			if part.FormName() == "name" {
				up.Name = string(val)
			} else {
				up.Format = string(val)
			}
		default:
			return 0, nil, badRequest("unexpected form field %q", part.FormName())
		}
		_ = part.Close()
	}
	if !seenFile {
		return 0, nil, domain.Invalid("file", "is required (multipart field \"file\")")
	}
	d, err := h.svc.UploadDataset(c.Request.Context(), actorFrom(c), up)
	if err != nil {
		return 0, nil, fmt.Errorf("upload dataset: %w", err)
	}
	return http.StatusCreated, d, nil
}
