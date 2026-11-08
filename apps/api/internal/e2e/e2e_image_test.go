package e2e

import (
	"strings"
	"testing"
)

// A debug send of an image returns the bytes base64-encoded, with the image's media type,
// so the UI can show it. Text responses keep bodyEncoding "text".
func TestImageResponseIsBase64(t *testing.T) {
	e := setup(t, options{allowPrivate: true})
	f := e.fixture()

	img := e.send(f, f.request("image", "GET", "/image", 0, nil))
	if img.Error != "" || img.Response == nil || img.Response.Status != 200 {
		t.Fatalf("send = %+v error %q", img.Response, img.Error)
	}
	if img.Response.BodyEncoding != "base64" {
		t.Fatalf("bodyEncoding = %q, want base64", img.Response.BodyEncoding)
	}
	if ct := img.Response.Headers["Content-Type"]; len(ct) != 1 || ct[0] != "image/png" {
		t.Errorf("content type = %v", ct)
	}
	// base64 of the PNG signature
	if !strings.HasPrefix(img.Response.Body, "iVBORw0KGgo") {
		t.Errorf("body is not the base64 of a PNG: %.40s", img.Response.Body)
	}
	if !checksPassed(img) {
		t.Errorf("default checks = %+v", img.Checks)
	}

	text := e.send(f, f.request("items", "GET", "/items", 0, nil))
	if text.Response == nil || text.Response.BodyEncoding != "text" || !strings.Contains(text.Response.Body, "[") {
		t.Errorf("a JSON response must stay text: %+v", text.Response)
	}
}
