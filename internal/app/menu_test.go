package app

import (
	"os"
	"path/filepath"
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

func TestRemoveWorktreeAction(t *testing.T) {
	w, c, _ := worktreeFixture(t)
	w.width = 28
	u := newUI(w)
	r := row{tree: c, path: c.Path, key: "tree:" + c.Path}
	u.rows = []row{{path: c.Repo}, r, {id: "%1", path: c.Path}}
	for _, r := range []row{u.rows[0], u.rows[2], {path: "/other", tree: Checkout{Path: "/other", Repo: c.Repo, Branch: "outside"}}} {
		u.menu(r)
		if strings.Contains(u.View(), "Remove worktree") {
			t.Fatalf("unexpected delete option on %+v", r)
		}
	}
	u.mode = ""
	u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonRight, X: 3, Y: 4})
	if !strings.Contains(u.View(), "Remove worktree") {
		t.Fatal(u.View())
	}
	box := u.menuBounds()
	u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: box.x + 1, Y: box.y + box.border + 2})
	view := ansi.Strip(u.View())
	for _, want := range []string{"Remove worktree?", filepath.Base(c.Repo), c.Branch, "branch will be kept", "[n] Cancel"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in %s", want, view)
		}
	}
	u.key(tea.KeyMsg{Type: tea.KeyEnter})
	if u.mode != "removeTree" {
		t.Fatal("enter should not authorize deletion")
	}
	u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if u.mode != "" || u.notice != "" {
		t.Fatal("unexpected confirmation after cancel")
	}
	u.menu(r)
	u.action(2)
	if err := os.WriteFile(filepath.Join(c.Path, "note"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	for range 2 {
		view = ansi.Strip(u.View())
		if !strings.Contains(view, "Untracked files present") || strings.Contains(view, removeTreeButton) {
			t.Fatal(view)
		}
		u.key(tea.KeyMsg{Type: tea.KeyEsc})
		u.menu(r)
		u.action(2)
	}
}
