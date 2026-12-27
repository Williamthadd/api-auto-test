package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/williamthadd/api-auto-test/apps/api/internal/domain"
	"github.com/williamthadd/api-auto-test/apps/api/internal/service"
)

// recorder is a Backend that only notes what is recorded and deleted. Anything
// else would panic.
type recorder struct {
	Backend
	deleted  []service.RequestToRemove
	started  []string
	outcomes []service.MCPActivityOutcome
}

func (r *recorder) ResolveActor(_ context.Context, u domain.User, id uint64, ip string) (domain.Actor, error) {
	return domain.Actor{UserID: u.ID, WorkspaceID: id, Role: domain.RoleEditor, IP: ip}, nil
}

func (r *recorder) StartMCPActivity(_ context.Context, a domain.Actor, tool string, _ domain.MCPAction, _, client string) (uint64, error) {
	r.started = append(r.started, strings.Join([]string{tool, client}, " by "))
	if a.WorkspaceID != 7 {
		panic("another workspace")
	}
	return uint64(len(r.started)), nil
}

func (r *recorder) FinishMCPActivity(_ context.Context, _ domain.Actor, _ uint64, o service.MCPActivityOutcome) error {
	r.outcomes = append(r.outcomes, o)
	return nil
}

func (r *recorder) RemoveRequests(_ context.Context, _ domain.Actor, items []service.RequestToRemove, preview bool) ([]domain.Request, error) {
	if !preview {
		r.deleted = append(r.deleted, items...)
	}
	out := make([]domain.Request, len(items))
	for i, item := range items {
		out[i] = domain.Request{ID: item.ID, RequestSpec: domain.RequestSpec{Name: item.Name, Method: "GET", URL: "https://example.test/a?token=abcdef123456"}}
	}
	return out, nil
}

func (r *recorder) ListAuthProfiles(context.Context, domain.Actor) ([]domain.AuthProfile, error) {
	return nil, nil
}

func TestLocalAsksBeforeEveryDelete(t *testing.T) {
	args := map[string]string{"delete_requests": `{"requests":[{"id":3,"name":"Old"}]}`}
	for tool, info := range toolActions {
		if info.action != domain.MCPDelete {
			continue
		}
		t.Run(tool, func(t *testing.T) {
			b := &recorder{}
			local := NewLocal(b, slog.New(slog.NewTextHandler(io.Discard, nil)))
			call := func(a Approval) LocalResult {
				t.Helper()
				res, err := local.Call(t.Context(), LocalCall{WorkspaceID: 7, Model: "m-1", Tool: tool, Args: json.RawMessage(args[tool]), Approval: a})
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			res := call(NotAsked)
			if len(res.Ask) != 1 || res.Ask[0].ID != 3 || res.Ask[0].Name != "Old" || strings.Contains(res.Ask[0].URL, "abcdef") || res.IsError || len(b.deleted) != 0 {
				t.Fatalf("not asked: %+v, deleted %v", res, b.deleted)
			}
			if o := b.outcomes[0]; o.Status != domain.MCPUnchanged || !strings.Contains(o.Summary, "Asked you to confirm") {
				t.Errorf("recorded as %+v", o)
			}
			if res := call(Declined); !res.IsError || !strings.Contains(res.Text, "said no") || len(res.Ask) != 0 || len(b.deleted) != 0 {
				t.Fatalf("declined: %+v, deleted %v", res, b.deleted)
			}
			if res := call(Approved); res.IsError || len(res.Ask) != 0 || len(b.deleted) != 1 || res.ActivityID != 3 || res.Status != domain.MCPDone {
				t.Fatalf("approved: %+v, deleted %v", res, b.deleted)
			}
			if want := tool + " by Bichon chat/m-1"; b.started[0] != want {
				t.Errorf("recorded as %q, want %q", b.started[0], want)
			}
		})
	}
}

func TestLocalTools(t *testing.T) {
	local := NewLocal(&recorder{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	instructions, tools, err := local.Describe(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != len(toolActions) || !strings.Contains(instructions, "cannot send requests") {
		t.Errorf("%d tools, instructions %q", len(tools), instructions)
	}
	for _, tool := range tools {
		var schema struct {
			Type       string
			Properties map[string]any
		}
		if err := json.Unmarshal(tool.Schema, &schema); err != nil || schema.Type != "object" {
			t.Errorf("%s: schema %s, %v", tool.Name, tool.Schema, err)
		}
		if _, ok := schema.Properties["workspaceId"]; ok || tool.Description == "" {
			t.Errorf("%s: a chat cannot choose the workspace: %s", tool.Name, tool.Schema)
		}
	}
	if res, err := local.Call(t.Context(), LocalCall{WorkspaceID: 7, Tool: "send_request"}); err != nil || !res.IsError || !strings.Contains(res.Text, "no tool with this name") {
		t.Errorf("unknown tool: %+v, %v", res, err)
	}
	// Whatever the AI says, it works in the workspace of the chat (the recorder refuses others).
	if res, err := local.Call(t.Context(), LocalCall{WorkspaceID: 7, Tool: "delete_requests", Args: json.RawMessage(`{"workspaceId":8,"requests":[{"id":3,"name":"Old"}]}`)}); err != nil || len(res.Ask) != 1 {
		t.Errorf("another workspace: %+v, %v", res, err)
	}
}

func TestHideCredentials(t *testing.T) {
	for in, want := range map[string]string{
		"use bearer authentication for the orders":        "",
		"Add Authorization: Bearer abcDEF123456ghiJKL789": "Add Authorization: [[hidden]]",
		"Create GET /users and an API key header":         "",
	} {
		out, masked := HideCredentials(in)
		if want == "" {
			want = in
		}
		if out != want || masked != (want != in) {
			t.Errorf("%q became %q (%v), want %q", in, out, masked, want)
		}
	}
}
