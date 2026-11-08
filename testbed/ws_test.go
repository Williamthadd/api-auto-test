package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestWebSocketEndpoints(t *testing.T) {
	srv := newTestServer(t)
	base := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx := t.Context()

	t.Run("echo returns each message", func(t *testing.T) {
		c, _, err := websocket.Dial(ctx, base+"/ws/echo", nil) //nolint:bodyclose // after an upgrade the response body is the connection
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.CloseNow() }()
		if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
			t.Fatal(err)
		}
		if _, got, err := c.Read(ctx); err != nil || string(got) != "ping" {
			t.Errorf("echo = %q, %v", got, err)
		}
	})

	t.Run("auth needs a token in the header or the query", func(t *testing.T) {
		if _, res, err := websocket.Dial(ctx, base+"/ws/auth", nil); err == nil || res == nil || res.StatusCode != 401 { //nolint:bodyclose // after an upgrade the response body is the connection
			t.Errorf("without a token: err %v response %v", err, res)
		}
		c, _, err := websocket.Dial(ctx, base+"/ws/auth?token="+BearerToken, nil) //nolint:bodyclose // after an upgrade the response body is the connection
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.CloseNow() }()
		if _, got, err := c.Read(ctx); err != nil || string(got) != `{"authenticated":true,"via":"query"}` {
			t.Errorf("hello = %q, %v", got, err)
		}
	})

	t.Run("ticker pushes numbered messages and then closes", func(t *testing.T) {
		c, _, err := websocket.Dial(ctx, base+"/ws/ticker?everyMs=5&count=3", nil) //nolint:bodyclose // after an upgrade the response body is the connection
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.CloseNow() }()
		for i := 1; i <= 3; i++ {
			if _, got, err := c.Read(ctx); err != nil || string(got) != fmt.Sprintf(`{"seq":%d}`, i) {
				t.Fatalf("message %d = %q, %v", i, got, err)
			}
		}
		if _, _, err := c.Read(ctx); err == nil {
			t.Error("the ticker must close after count messages")
		}
	})
}
