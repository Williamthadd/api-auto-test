package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// ErrorBody is the JSON envelope for every error response.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail describes an error. Code is stable and machine-readable;
// Message is for humans and must never contain secrets or internal details.
type ErrorDetail struct {
	Code      string              `json:"code"`
	Message   string              `json:"message"`
	RequestID string              `json:"requestId,omitempty"`
	Fields    []domain.FieldError `json:"fields,omitempty"`
}

func writeError(c *gin.Context, status int, code, message string) {
	c.JSON(status, ErrorBody{Error: ErrorDetail{Code: code, Message: message, RequestID: RequestIDFrom(c)}})
}

// requestError is a transport-level problem (bad JSON, wrong content type, ...).
type requestError struct {
	status int
	code   string
	msg    string
}

func (e *requestError) Error() string { return e.msg }

func badRequest(format string, args ...any) error {
	return &requestError{status: http.StatusBadRequest, code: "bad_request", msg: fmt.Sprintf(format, args...)}
}

// respondError maps an error to its HTTP response. Unexpected errors are
// logged with the request id and reported generically.
func respondError(c *gin.Context, logger *slog.Logger, err error) {
	var (
		re  *requestError
		ve  *domain.ValidationError
		mbe *http.MaxBytesError
		pe  *domain.PolicyError
		ue  *domain.UnavailableError
	)
	switch {
	case errors.As(err, &re):
		writeError(c, re.status, re.code, re.msg)
	case errors.As(err, &mbe):
		writeError(c, http.StatusRequestEntityTooLarge, "body_too_large", fmt.Sprintf("request body exceeds %d bytes", mbe.Limit))
	case errors.As(err, &ve):
		c.JSON(http.StatusBadRequest, ErrorBody{Error: ErrorDetail{
			Code: "validation_failed", Message: "some fields are invalid", RequestID: RequestIDFrom(c), Fields: ve.Fields,
		}})
	case errors.As(err, &pe):
		writeError(c, http.StatusForbidden, pe.Code, pe.Message)
	case errors.As(err, &ue):
		status := http.StatusServiceUnavailable
		if ue.Code == "debug_timeout" {
			status = http.StatusGatewayTimeout
		} else if strings.HasPrefix(ue.Code, "ai_") {
			status = http.StatusBadGateway
		}
		writeError(c, status, ue.Code, ue.Message)
	case errors.Is(err, domain.ErrNotFound):
		writeError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, domain.ErrForbidden):
		writeError(c, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, domain.ErrConflict):
		writeError(c, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, domain.ErrUnauthenticated):
		writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
	default:
		logger.ErrorContext(c.Request.Context(), "request failed", "request_id", RequestIDFrom(c), "error", err)
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
	}
	c.Abort()
}

// decodeJSON strictly decodes a JSON body: the Content-Type must be
// application/json (which also forces a CORS preflight for cross-site
// callers), unknown fields and trailing data are rejected.
func decodeJSON(c *gin.Context, dst any) error {
	if c.ContentType() != "application/json" {
		return &requestError{status: http.StatusUnsupportedMediaType, code: "unsupported_media_type", msg: "Content-Type must be application/json"}
	}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var (
			syn *json.SyntaxError
			typ *json.UnmarshalTypeError
			mbe *http.MaxBytesError
		)
		switch {
		case errors.As(err, &mbe):
			return err
		case errors.Is(err, io.EOF):
			return badRequest("request body is empty")
		case errors.As(err, &syn):
			return badRequest("malformed JSON at byte %d", syn.Offset)
		case errors.As(err, &typ):
			return badRequest("field %q must be %s", typ.Field, typ.Type.String())
		case strings.HasPrefix(err.Error(), "json: unknown field"):
			return badRequest("%s", strings.TrimPrefix(err.Error(), "json: "))
		default:
			return badRequest("invalid JSON: %s", err.Error())
		}
	}
	if dec.More() {
		return badRequest("unexpected data after the JSON body")
	}
	return nil
}
