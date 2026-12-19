package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const updateMenu = `Update available · 0.177.4 → 999.0.0
  Release notes: https://github.com/openai/codex/releases/latest

› 1. Update now (runs a command)
  2. Skip
  3. Skip until next version

  enter continue · esc skip`

const hookMenu = `Hooks need review
  1 hook is new or changed.
  Hooks can run outside the sandbox after you trust them.

  1. Review hooks
  2. Trust all and continue
› 3. Continue without trusting (hooks won't run)

  enter confirm · esc skip`

func TestCodexStartupStatus(t *testing.T) {
	for _, tc := range []struct{ screen, state, kind string }{
		{updateMenu, "needs_decision", "update_decision"},
		{hookMenu, "needs_decision", "hook_review"},
		{"Trust this folder?\n› 1. Trust and continue\n  2. Open restricted", "needs_decision", "folder_trust"},
		{"Welcome to Codex, OpenAI's command-line coding agent\n> 1. Sign in with ChatGPT\n  2. Sign in with Device Code", "needs_sign_in", "authentication"},
		{"Welcome to Codex\nFinish signing in via your browser\nhttps://example.com/private", "needs_sign_in", "authentication"},
		{"Welcome to Codex\n2. Enter this one-time code after you are signed in\nprivate", "needs_sign_in", "authentication"},
		{"Welcome to Codex\nPaste or type your API key below.\nprivate", "needs_sign_in", "authentication"},
		{"", "starting", ""},
		{"✨ Update available! Run npm install -g @openai/codex to update.\n› Ask Codex to do anything", "starting", ""},
		{"Hooks\n1 hook needs review before it can run.", "starting", ""},
		{"Codex setup for /tmp/repo\nWhich hooks can Codex use for this session?", "starting", ""},
		{"Welcome to Codex\n✓ Signed in with your ChatGPT account", "starting", ""},
	} {
		got := codexStartupStatus(tc.screen)
		if got.CanSubmit || got.State != tc.state {
			t.Fatalf("screen %q: %+v", tc.screen, got)
		}
		b := got.Blocker
		if tc.kind == "" {
			if b != nil {
				t.Fatalf("unexpected blocker %+v for %q", b, tc.screen)
			}
			continue
		}
		if b == nil || b.Source != "terminal" || b.Kind != tc.kind || b.Question == "" || len(b.Choices) != 0 {
			t.Fatalf("expected terminal blocker %q, got %+v", tc.kind, b)
		}
		if data, err := json.Marshal(got); err != nil || strings.Contains(string(data), "private") {
			t.Fatalf("status disclosed screen contents or failed to encode: %s, %v", data, err)
		}
	}
}

func TestAgentStatusRechecksStartupScreen(t *testing.T) {
	dir := t.TempDir()
	// No app-server socket yet. Only a visible screen capture of this pane is allowed.
	script := `#!/bin/sh
shift 4
[ "$*" = "capture-pane -p -t %2" ] || exit 1
printf '%s' "$SCREEN"
`
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	w := newWorkspace(runtimePaths{dir: dir}, "%0")
	w.active = "%1"
	a := newCodexAgent(dir, "/repo", "/repo")
	w.terms["%2"] = &tracked{term: Terminal{ID: "%2"}, agent: a}
	t.Setenv("SCREEN", updateMenu)
	for _, step := range setupSteps {
		got, err := w.agentStatus(t.Context(), "%2")
		if err != nil || got.Blocker == nil || got.Blocker.Kind != step.Kind || got.Blocker.Source != "kowloon" || got.CanSubmit {
			t.Fatalf("expected Kowloon setup %q, got %+v, %v", step.Kind, got, err)
		}
		if err := chooseSetup(dir, step.Kind, step.Choices[0]); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ screen, kind string }{{updateMenu, "update_decision"}, {hookMenu, "hook_review"}} {
		t.Setenv("SCREEN", tc.screen)
		got, err := w.agentStatus(t.Context(), "%2")
		if err != nil || got.Blocker == nil || got.Blocker.Kind != tc.kind || got.CanSubmit {
			t.Fatalf("expected %s, got %+v, %v", tc.kind, got, err)
		}
	}
	if err := chooseSetup(dir, "hook_review", "continue_without_hooks"); err == nil {
		t.Fatal("answer_setup accepted a Codex terminal prompt")
	}
	t.Setenv("SCREEN", "")
	got, err := w.agentStatus(t.Context(), "%2")
	if err != nil || got.Blocker != nil || got.State != "starting" || got.CanSubmit || w.active != "%1" {
		t.Fatalf("stale blocker or focus change: %+v, %v, active %s", got, err, w.active)
	}
}
