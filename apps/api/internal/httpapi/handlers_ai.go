package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/williamthadd/api-auto-test/apps/api/internal/aichat"
	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/mcpserver"
)

func whoFrom(c *gin.Context) aichat.Who {
	return aichat.Who{Actor: actorFrom(c), Caller: mcpserver.Caller{User: userFrom(c), IP: c.ClientIP()}}
}

func (h *api) listAIProviders(c *gin.Context) (int, any, error) {
	p, err := h.chat.Providers(c.Request.Context(), userFrom(c).ID)
	return http.StatusOK, list(p), err
}

// connectAIProvider stores an API key. It is never returned.
func (h *api) connectAIProvider(c *gin.Context) (int, any, error) {
	var body struct {
		Key string `json:"key"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.chat.ConnectKey(c.Request.Context(), userFrom(c), c.ClientIP(), domain.AIProvider(c.Param("provider")), body.Key)
}

// disconnectAIProvider forgets a key or login. loggedOut is false if the provider
// could not be reached, so that the person can end the login there.
func (h *api) disconnectAIProvider(c *gin.Context) (int, any, error) {
	ended, err := h.chat.Disconnect(c.Request.Context(), userFrom(c), c.ClientIP(), domain.AIProvider(c.Param("provider")))
	return http.StatusOK, gin.H{"loggedOut": ended}, err
}

const aiLoginPath = "/ai/login/callback/"

// startAILogin returns the page of the provider where the person logs in. The page
// leads back to the address at which the person has opened the app.
func (h *api) startAILogin(c *gin.Context) (int, any, error) {
	var body struct {
		OtherAccount bool `json:"otherAccount"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	p := domain.AIProvider(c.Param("provider"))
	address, err := h.chat.StartLogin(c.Request.Context(), userFrom(c), p, c.GetHeader("Origin"), "/api/v1"+aiLoginPath+string(p), body.OtherAccount)
	return http.StatusOK, gin.H{"url": address}, err
}

func (h *api) cancelAILogin(c *gin.Context) (int, any, error) {
	h.chat.CancelLogin(userFrom(c), domain.AIProvider(c.Param("provider")))
	return noContent, nil, nil
}

const aiLoginStyle = `body{font:16px/1.5 system-ui,sans-serif;max-width:32rem;margin:15vh auto;padding:0 1.5rem;text-align:center}`

var (
	aiLoginPage = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="color-scheme" content="light dark">
<title>Bichon Test</title><style>` + aiLoginStyle + `</style></head>
<body>{{if .}}<h1>Not connected</h1><p>{{.}}</p><p>Close this window and go back to Bichon Test.</p>
{{else}}<h1>Connected</h1><p>You can close this window and go back to Bichon Test.</p>{{end}}</body></html>
`))
	aiLoginPolicy = func() string {
		sum := sha256.Sum256([]byte(aiLoginStyle))
		return "default-src 'none'; frame-ancestors 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}()
)

// finishAILogin is where the page of a provider leads back to. The browser may come
// here without being logged in to the app: the state in the address is the proof.
func (h *api) finishAILogin(c *gin.Context) {
	problem := h.chat.FinishLogin(c.Request.Context(), c.ClientIP(), domain.AIProvider(c.Param("provider")), c.Request.URL.Query())
	var page bytes.Buffer
	if err := aiLoginPage.Execute(&page, problem); err != nil {
		respondError(c, h.logger, err)
		return
	}
	status := http.StatusOK
	if problem != "" {
		status = http.StatusBadRequest
	}
	c.Header("Content-Security-Policy", aiLoginPolicy)
	c.Data(status, "text/html; charset=utf-8", page.Bytes())
}

func (h *api) listAIModels(c *gin.Context) (int, any, error) {
	m, err := h.chat.Models(c.Request.Context(), userFrom(c).ID, domain.AIProvider(c.Param("provider")))
	return http.StatusOK, list(m), err
}

func (h *api) listAIChats(c *gin.Context) (int, any, error) {
	out, err := h.chat.List(c.Request.Context(), whoFrom(c))
	return http.StatusOK, list(out), err
}

func (h *api) createAIChat(c *gin.Context) (int, any, error) {
	var body struct {
		Provider domain.AIProvider `json:"provider"`
		Model    string            `json:"model"`
		Title    string            `json:"title"`
	}
	if err := decodeJSON(c, &body); err != nil {
		return 0, nil, err
	}
	out, err := h.chat.Create(c.Request.Context(), whoFrom(c), body.Provider, body.Model, body.Title)
	return http.StatusCreated, out, err
}

func (h *api) getAIChat(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	out, err := h.chat.Get(c.Request.Context(), whoFrom(c), id)
	return http.StatusOK, out, err
}

func (h *api) deleteAIChat(c *gin.Context) (int, any, error) {
	id, err := idParam(c, "id")
	if err != nil {
		return 0, nil, err
	}
	return noContent, nil, h.chat.Delete(c.Request.Context(), whoFrom(c), id)
}

// sendAIMessage adds a message of the person and streams what the AI does.
func (h *api) sendAIMessage(c *gin.Context) {
	h.streamAITurn(c, func(ctx context.Context, id uint64) (*aichat.Turn, error) {
		var body struct {
			Text string             `json:"text"`
			Open *domain.AIOpenItem `json:"open"`
		}
		if err := decodeJSON(c, &body); err != nil {
			return nil, err
		}
		return h.chat.Send(ctx, whoFrom(c), id, body.Text, body.Open)
	})
}

// decideAIDelete answers whether the AI may delete something, and streams how it goes on.
func (h *api) decideAIDelete(c *gin.Context) {
	h.streamAITurn(c, func(ctx context.Context, id uint64) (*aichat.Turn, error) {
		var body struct {
			CallID  string `json:"callId"`
			Approve *bool  `json:"approve"`
		}
		if err := decodeJSON(c, &body); err != nil {
			return nil, err
		}
		if body.Approve == nil {
			return nil, domain.Invalid("approve", "is required")
		}
		return h.chat.Decide(ctx, whoFrom(c), id, body.CallID, *body.Approve)
	})
}

const (
	aiPing         = 15 * time.Second
	aiWriteTimeout = 30 * time.Second
)

// aiStreamEnd is the last line of a stream that was not cut off.
type aiStreamEnd struct {
	Done  bool   `json:"done"`
	Error string `json:"error,omitempty"`
}

// streamAITurn starts a turn and streams its events, one JSON object per line.
// An empty object only keeps the connection open. The turn ends when the client
// closes the connection. Errors before the first event are normal error responses.
func (h *api) streamAITurn(c *gin.Context, start func(context.Context, uint64) (*aichat.Turn, error)) {
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	turn, err := start(c.Request.Context(), id)
	if err != nil {
		respondError(c, h.logger, err)
		return
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()

	// An answer can take longer than the server's read and write timeouts.
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Time{})
	c.Header("Content-Type", "application/x-ndjson")
	c.Header("X-Accel-Buffering", "no") // nginx passes every line on at once
	c.Status(http.StatusOK)
	var mu sync.Mutex
	send := func(v any) {
		b, err := json.Marshal(v)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			_ = rc.SetWriteDeadline(time.Now().Add(aiWriteTimeout))
			if _, err = c.Writer.Write(append(b, '\n')); err == nil {
				err = rc.Flush()
			}
		}
		if err != nil {
			cancel()
		}
	}

	var pings sync.WaitGroup
	pings.Go(func() {
		tick := time.NewTicker(aiPing)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				send(struct{}{})
			}
		}
	})
	err = turn.Run(ctx, func(e aichat.Event) { send(e) })
	end := aiStreamEnd{Done: true}
	if err != nil {
		h.logger.ErrorContext(ctx, "ai chat failed", "request_id", RequestIDFrom(c), "chat_id", id, "error", err)
		end.Error = "internal server error"
	}
	send(end)
	cancel()
	pings.Wait() // nothing may write after the handler has returned
}
