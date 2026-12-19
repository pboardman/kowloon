package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPToolDiscovery(t *testing.T) {
	w := newWorkspace(runtimePaths{}, "%0")
	w.key = "test-key"
	server := httptest.NewServer(w.handler())
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             server.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: bearerTransport(w.key)},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	init := session.InitializeResult()
	if init.ServerInfo.Name != "kowloon" || init.ServerInfo.Description == "" {
		t.Fatalf("unexpected server info: %+v", init.ServerInfo)
	}
	for _, name := range []string{"Kowloon", "list_workspace", "inspect_worktree", "remove_worktree", "get_agent_status", "submit_prompt", "wait_for_run", "read_terminal", "send_input"} {
		if !strings.Contains(init.Instructions, name) {
			t.Errorf("server instructions missing %q", name)
		}
	}

	tools := map[string]*mcp.Tool{}
	for tool, err := range session.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(tool.Description) == "" || tool.Annotations == nil {
			t.Fatalf("missing description or annotations for %s", tool.Name)
		}
		tools[tool.Name] = tool
	}
	for _, group := range []struct {
		names                                        string
		readOnly, idempotent, destructive, openWorld bool
	}{
		{names: "list_workspace inspect_worktree read_terminal wait_for_state get_agent_status get_run wait_for_run list_questions", readOnly: true},
		{names: "save_session list_conversations select_terminal set_agent_mode set_agent_bell resize_sidebar", idempotent: true},
		{names: "close_terminal remove_worktree wait_for_next_event", destructive: true},
		{names: "open_repo new_terminal create_worktree launch_codex launch_claude create_or_open_workspace", openWorld: true},
		{names: "send_input submit_prompt answer_setup answer_question", destructive: true, openWorld: true},
	} {
		for _, name := range strings.Fields(group.names) {
			tool := tools[name]
			if tool == nil {
				t.Errorf("missing tool %s", name)
				continue
			}
			delete(tools, name)
			a := tool.Annotations
			if a.ReadOnlyHint != group.readOnly || a.IdempotentHint != group.idempotent ||
				a.OpenWorldHint == nil || *a.OpenWorldHint != group.openWorld ||
				!group.readOnly && (a.DestructiveHint == nil || *a.DestructiveHint != group.destructive) {
				t.Errorf("unexpected hints for %s: %+v", name, a)
			}
		}
	}
	for name := range tools {
		t.Errorf("unclassified tool %s", name)
	}
}
