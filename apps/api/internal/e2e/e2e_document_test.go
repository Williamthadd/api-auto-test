package e2e

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
)

// Documents come back whole from a debug send, base64-encoded, with the type their bytes
// announce: a PDF with no Content-Type header is still a PDF, and a PDF over the text display
// limit (256 KiB) is not cut. The UI can then show a PDF and offer a Word file for download.
func TestDocumentResponses(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()

	send := func(t *testing.T, name string) (*domain.DebugResponse, []byte) {
		t.Helper()
		res := e.send(f, f.request(name, "GET", "/documents/"+name, 0, nil))
		if res.Error != "" || res.Response == nil || res.Response.Status != 200 {
			t.Fatalf("%s: response %+v error %q", name, res.Response, res.Error)
		}
		if res.Response.BodyEncoding != "base64" {
			t.Fatalf("%s: bodyEncoding = %q, want base64", name, res.Response.BodyEncoding)
		}
		raw, err := base64.StdEncoding.DecodeString(res.Response.Body)
		if err != nil {
			t.Fatalf("%s: body is not base64: %v", name, err)
		}
		return res.Response, raw
	}

	t.Run("an unlabeled PDF is recognized and returned whole", func(t *testing.T) {
		resp, raw := send(t, "pdf-unlabeled")
		if resp.BodyMime != "application/pdf" || resp.BodyTruncated {
			t.Errorf("mime %q truncated %v", resp.BodyMime, resp.BodyTruncated)
		}
		if !strings.HasPrefix(string(raw), "%PDF-1.4") || len(raw) != resp.BodyBytes {
			t.Errorf("decoded %d bytes of %d, starts %.12q", len(raw), resp.BodyBytes, raw)
		}
	})

	t.Run("a PDF over 256 KiB is not cut at the text limit", func(t *testing.T) {
		resp, raw := send(t, "pdf-large")
		if resp.BodyMime != "application/pdf" || resp.BodyTruncated || len(raw) <= 256<<10 {
			t.Errorf("mime %q truncated %v decoded %d bytes", resp.BodyMime, resp.BodyTruncated, len(raw))
		}
		if !strings.HasSuffix(string(raw), "%%EOF\n") || len(raw) != resp.BodyBytes {
			t.Errorf("the document is incomplete: %d of %d bytes", len(raw), resp.BodyBytes)
		}
	})

	t.Run("a Word document is recognized from its zip parts", func(t *testing.T) {
		resp, raw := send(t, "docx")
		if resp.BodyMime != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
			t.Errorf("mime = %q", resp.BodyMime)
		}
		if !strings.HasPrefix(string(raw), "PK\x03\x04") {
			t.Errorf("not a zip archive: %.8q", raw)
		}
	})
}
