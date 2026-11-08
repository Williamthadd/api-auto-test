package main

import (
	"strings"
	"testing"
)

func TestImageEndpointServesPNG(t *testing.T) {
	srv := newTestServer(t)
	res, body := call(t, srv, "GET", "/image", "", nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("status %d type %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(body, "\x89PNG\r\n\x1a\n") {
		t.Errorf("body does not start with the PNG signature")
	}
}
