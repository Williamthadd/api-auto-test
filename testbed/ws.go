package main

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// WebSocket endpoints for tests (test-only).
//
//	/ws/echo                      echoes every message
//	/ws/auth                      needs the bearer token in the Authorization header or ?token=;
//	                              sends {"authenticated":true,"via":...} first
//	/ws/ticker?everyMs=&count=    pushes {"seq":n} every everyMs, count messages, then closes

// Hijack lets WebSocket upgrades through the request recorder.
func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := s.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer cannot be hijacked")
	}
	return h.Hijack()
}

func acceptWS(w http.ResponseWriter, r *http.Request) (*websocket.Conn, bool) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
	return c, err == nil
}

func echo(r *http.Request, c *websocket.Conn) {
	for {
		typ, data, err := c.Read(r.Context())
		if err != nil {
			return
		}
		if err := c.Write(r.Context(), typ, data); err != nil {
			return
		}
	}
}

func wsEcho(w http.ResponseWriter, r *http.Request) {
	c, ok := acceptWS(w, r)
	if !ok {
		return
	}
	defer func() { _ = c.CloseNow() }()
	echo(r, c)
}

func wsAuth(w http.ResponseWriter, r *http.Request) {
	via, tok := "header", strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if tok == "" || tok == r.Header.Get("Authorization") {
		via, tok = "query", r.URL.Query().Get("token")
	}
	if !equal(tok, BearerToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	c, ok := acceptWS(w, r)
	if !ok {
		return
	}
	defer func() { _ = c.CloseNow() }()
	if err := c.Write(r.Context(), websocket.MessageText, []byte(`{"authenticated":true,"via":"`+via+`"}`)); err != nil {
		return
	}
	echo(r, c)
}

func queryInt(r *http.Request, name string, def, lo, hi int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	return min(max(n, lo), hi)
}

func wsTicker(w http.ResponseWriter, r *http.Request) {
	every := queryInt(r, "everyMs", 100, 1, 60000)
	count := queryInt(r, "count", 10, 1, 1000)
	c, ok := acceptWS(w, r)
	if !ok {
		return
	}
	defer func() { _ = c.CloseNow() }()
	for i := 1; i <= count; i++ {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Duration(every) * time.Millisecond):
		}
		if err := c.Write(r.Context(), websocket.MessageText, []byte(`{"seq":`+strconv.Itoa(i)+`}`)); err != nil {
			return
		}
	}
	_ = c.Close(websocket.StatusNormalClosure, "done")
}
