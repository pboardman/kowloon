package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestActionsPopup(t *testing.T) {
	u := newUI(newWorkspace(runtimePaths{}, "%0"))
	u.width, u.height = 32, 18
	u.rows = []row{{path: "/repo", id: "%1", label: "selected terminal"}}
	u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonRight, X: 30, Y: 3})
	view := ansi.Strip(u.View())
	if !strings.Contains(view, "REPOSITORIES") || !strings.Contains(view, "selected terminal") || !strings.Contains(view, "Rename terminal") {
		t.Fatal(view)
	}
	u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 0, Y: 6})
	if u.mode != "" {
		t.Fatal("outside click did not dismiss menu")
	}
	u.width, u.height = 8, 3
	u.menu(u.selected())
	for range 3 {
		u.key(tea.KeyMsg{Type: tea.KeyDown})
	}
	for _, line := range strings.Split(u.View(), "\n") {
		if ansi.StringWidth(line) > u.width {
			t.Fatal(line)
		}
	}
	u.key(tea.KeyMsg{Type: tea.KeyEnter})
	if u.mode != "close" {
		t.Fatal(u.mode)
	}
}

func TestRepoClickSelectsCommandTarget(t *testing.T) {
	dir := t.TempDir()
	w := newWorkspace(runtimePaths{dir: dir, config: dir}, "%0")
	w.width, w.active = 32, "%2"
	w.terms["%1"] = &tracked{term: Terminal{ID: "%1", Checkout: Checkout{Repo: "/alpha", Path: "/alpha"}}}
	w.terms["%2"] = &tracked{term: Terminal{ID: "%2", Checkout: Checkout{Repo: "/beta", Path: "/beta"}}}
	u := newUI(w)
	for _, action := range []tea.MouseAction{tea.MouseActionPress, tea.MouseActionRelease} {
		u.mouse(tea.MouseMsg{Action: action, Button: tea.MouseButtonLeft, X: 3, Y: 3})
	}
	u.rebuild()
	if u.selected().key != "repo:/alpha" || w.active != "%2" || u.notice != "" {
		t.Fatalf("selected %q, active %q, notice %q", u.selected().key, w.active, u.notice)
	}
	u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("m")})
	if u.mode != "menu" || u.path != "/alpha" || u.id != "" {
		t.Fatalf("actions for mode %q, path %q, terminal %q", u.mode, u.path, u.id)
	}
}
