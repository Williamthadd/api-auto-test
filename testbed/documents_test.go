package main

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestDocumentEndpoints(t *testing.T) {
	srv := newTestServer(t)

	t.Run("a labeled PDF", func(t *testing.T) {
		res, body := call(t, srv, "GET", "/documents/pdf", "", nil)
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/pdf" {
			t.Fatalf("status %d type %q", res.StatusCode, res.Header.Get("Content-Type"))
		}
		if !strings.HasPrefix(body, "%PDF-1.4") || !strings.HasSuffix(body, "%%EOF\n") {
			t.Errorf("not a complete PDF: %.30q ... %q", body, body[max(0, len(body)-10):])
		}
	})

	t.Run("a PDF with no content type sends no Content-Type header", func(t *testing.T) {
		res, body := call(t, srv, "GET", "/documents/pdf-unlabeled", "", nil)
		if res.StatusCode != 200 {
			t.Fatalf("status %d", res.StatusCode)
		}
		if values, ok := res.Header["Content-Type"]; ok {
			t.Errorf("Content-Type header present: %q", values)
		}
		if !strings.HasPrefix(body, "%PDF-1.4") {
			t.Errorf("body does not start with the PDF header: %.20q", body)
		}
	})

	t.Run("a PDF over the text display limit is sent whole", func(t *testing.T) {
		res, body := call(t, srv, "GET", "/documents/pdf-large", "", nil)
		if res.StatusCode != 200 || len(body) <= 256<<10 || !strings.HasSuffix(body, "%%EOF\n") {
			t.Errorf("status %d, %d bytes, complete %v", res.StatusCode, len(body), strings.HasSuffix(body, "%%EOF\n"))
		}
	})

	t.Run("a Word document is a zip with the document part and an attachment name", func(t *testing.T) {
		res, body := call(t, srv, "GET", "/documents/docx", "", nil)
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != docxType {
			t.Fatalf("status %d type %q", res.StatusCode, res.Header.Get("Content-Type"))
		}
		if cd := res.Header.Get("Content-Disposition"); cd != `attachment; filename="report.docx"` {
			t.Errorf("content disposition = %q", cd)
		}
		zr, err := zip.NewReader(bytes.NewReader([]byte(body)), int64(len(body)))
		if err != nil {
			t.Fatalf("not a zip archive: %v", err)
		}
		found := false
		for _, f := range zr.File {
			found = found || f.Name == "word/document.xml"
		}
		if !found {
			t.Errorf("word/document.xml missing from %d entries", len(zr.File))
		}
	})

	t.Run("unknown documents are not found", func(t *testing.T) {
		if res, _ := call(t, srv, "GET", "/documents/nope", "", nil); res.StatusCode != 404 {
			t.Errorf("status %d", res.StatusCode)
		}
	})
}
