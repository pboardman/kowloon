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
