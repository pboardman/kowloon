package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	firstThread  = "01a29645-ce60-7960-8717-a5175c970040"
	secondThread = "01a29645-ce60-7960-8717-a5175c970041"
)

func TestMatchCodex(t *testing.T) {
	roots := []codexThread{
		{ID: firstThread, Cwd: "/repo", Name: "Review tests"},
		{ID: secondThread, Cwd: "/repo", Preview: "Review snapshots"},
		{ID: "01a29645-ce60-7960-8717-a5175c970042", Cwd: "/other", Name: "Review tests"},
	}
	for title, want := range map[string]string{
		"Review tests | repo":       firstThread,
		"⠋ Review snapshots | repo": secondThread,
		"Review snap... | repo":     secondThread,
		"Review ... | repo":         resumePicker,
		"repo":                      "",
		"Unrelated | repo":          "",
		"":                          "",
	} {
		if got := matchCodex(roots, "/repo", title, false); got != want {
			t.Errorf("title %q: got %q, want %q", title, got, want)
		}
	}
	if got := matchCodex(roots[:1], "/repo", "", false); got != "" {
		t.Fatal("guessed the only shared conversation", got)
	}
	if got := matchCodex(roots[:1], "/repo", "", true); got != firstThread {
		t.Fatal("lost the private conversation", got)
	}
}

func TestClaudeSwitchWhileIdle(t *testing.T) {
	w := newWorkspace(runtimePaths{config: t.TempDir()}, "%0")
	w.instance = "test"
	w.terms["%1"] = &tracked{term: Terminal{ID: "%1", CWD: "/repo", Program: "claude"}, claudePane: true}
	for _, tc := range []struct{ id, want string }{
		{firstThread, firstThread},
		{secondThread, secondThread},
		{"--continue", secondThread},
	} {
		w.applyEvent(statusEvent{Pane: "%1", Program: "claude", State: "idle", Thread: tc.id})
		s, err := w.p.readSession()
		if err != nil || len(s.Panes) != 1 {
			t.Fatal(s, err)
		}
		if s.Panes[0].Thread != tc.want {
			t.Fatalf("saved %q, want %q", s.Panes[0].Thread, tc.want)
		}
	}
}

// Use foreground processes with real tmux devices. They expose only the
// session metadata used by each CLI and print their arguments on restore.
func testManualRecovery(t *testing.T, p runtimePaths, repo string, tool func(string, any, any)) {
	t.Helper()
	if err := dispatch([]string{"--stop"}); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(repo, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KOWLOON_TEST_AGENT", "1")
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(repo, ".claude"))
	for _, name := range []string{"codex", "claude"} {
		if err := os.Symlink(p.exe, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := dispatch([]string{"--detach", "--no-restore"}); err != nil {
		t.Fatal(err)
	}
	waitFor := func(id, text string) {
		t.Helper()
		var screen string
		for range 80 {
			screen, _ = p.tm("capture-pane", "-p", "-t", id)
			if strings.Contains(screen, text) {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("expected %q in %s, got %s", text, id, screen)
	}
	agents := []struct{ program, arg, thread string }{
		{"codex", "resume", firstThread},
		{"codex", "resume", secondThread},
		{"claude", "--resume", "d5816ac5-2bb1-43e4-b0f5-db88ff4a04ce"},
	}
	for _, a := range agents {
		var term Terminal
		tool("new_terminal", pathArgs{repo}, &term)
		tool("send_input", inputArgs{ID: term.ID, Text: a.program + " start " + a.thread, Key: "Enter"}, nil)
		waitFor(term.ID, "agent ready")
	}
	for _, flag := range []string{"--restart", "--stop", "--detach"} {
		if err := dispatch([]string{flag}); err != nil {
			t.Fatal(err)
		}
	}
	var snap Snapshot
	tool("list_workspace", noArgs{}, &snap)
	if len(snap.Terminals) != len(agents) {
		t.Fatal(snap)
	}
	for i, a := range agents {
		waitFor(snap.Terminals[i].ID, "restored "+a.arg+" "+a.thread)
	}
}

func runTestAgent(name string, args []string) {
	if name == "claude" && strings.Join(args, " ") == "agents --json" {
		data, _ := os.ReadFile(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "test-agents.json"))
		fmt.Println(string(data))
		return
	}
	if len(args) == 2 && args[0] == "start" {
		if name == "codex" {
			f, err := os.Create("rollout-test-" + args[1] + ".jsonl")
			if err != nil {
				panic(err)
			}
			defer f.Close()
		} else {
			dir := os.Getenv("CLAUDE_CONFIG_DIR")
			if err := os.MkdirAll(dir, 0700); err != nil {
				panic(err)
			}
			data := fmt.Sprintf(`[{"pid":%d,"sessionId":"%s","kind":"interactive","status":"idle"}]`, os.Getpid(), args[1])
			if err := os.WriteFile(filepath.Join(dir, "test-agents.json"), []byte(data), 0600); err != nil {
				panic(err)
			}
		}
		fmt.Println("agent ready")
	} else {
		if len(args) >= 2 && args[0] == "--settings" {
			args = args[2:]
		}
		fmt.Println("restored", strings.Join(args, " "))
	}
	fmt.Scanln()
}
