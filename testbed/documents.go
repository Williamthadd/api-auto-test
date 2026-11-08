package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// largePDFPadding makes /documents/pdf-large bigger than the text display limit (256 KiB), so
// tests can check that a binary response is not cut at that size.
const largePDFPadding = 700 << 10

const docxType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

// serveDocument serves small documents for the response viewer (test-only):
//
//	/documents/pdf            a PDF, labeled application/pdf
//	/documents/pdf-unlabeled  the same PDF with no Content-Type header at all
//	/documents/pdf-large      a PDF over 256 KiB, labeled application/octet-stream
//	/documents/docx           a Word document, sent as an attachment
func serveDocument(w http.ResponseWriter, r *http.Request) {
	switch strings.TrimPrefix(r.URL.Path, "/documents/") {
	case "pdf":
		writeDocument(w, "application/pdf", buildPDF(""))
	case "pdf-unlabeled":
		writeDocument(w, "", buildPDF(""))
	case "pdf-large":
		writeDocument(w, "application/octet-stream", buildPDF(strings.Repeat("x", largePDFPadding)))
	case "docx":
		doc, err := buildDOCX()
		if err != nil {
			http.Error(w, "build failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="report.docx"`)
		writeDocument(w, docxType, doc)
	default:
		http.NotFound(w, r)
	}
}

// writeDocument sends body with the given Content-Type. An empty type sends no Content-Type
// header: an explicit empty entry stops net/http from sniffing one.
func writeDocument(w http.ResponseWriter, contentType string, body []byte) {
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	} else {
		w.Header()["Content-Type"] = []string{}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// buildPDF returns a one-page PDF with a line of text. comment is written as a PDF comment
// after the header, which lets a test make the file larger without changing its content.
func buildPDF(comment string) []byte {
	content := "BT /F1 24 Tf 72 720 Td (Hello from the testbed) Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%" + comment + "\n")
	offsets := make([]int, len(objects))
	for i, obj := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return buf.Bytes()
}

// buildDOCX returns a minimal Word document (a zip archive with one paragraph).
func buildDOCX() ([]byte, error) {
	parts := []struct{ name, body string }{
		{"[Content-Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="` + docxType + `.main+xml"/>` +
			`</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
			`</Relationships>`},
		{"word/document.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			`<w:p><w:r><w:t>Hello from the testbed</w:t></w:r></w:p>` +
			`</w:body></w:document>`},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range parts {
		f, err := zw.Create(p.name)
		if err != nil {
			return nil, fmt.Errorf("creating %s: %w", p.name, err)
		}
		if _, err := f.Write([]byte(p.body)); err != nil {
			return nil, fmt.Errorf("writing %s: %w", p.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("closing the archive: %w", err)
	}
	return buf.Bytes(), nil
}
