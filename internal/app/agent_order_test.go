package app

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestMoveSelectedAgent(t *testing.T) {
	w := newWorkspace(runtimePaths{config: t.TempDir()}, "%0")
	w.instance, w.active, w.agentMode = "test", "%1", true
	for _, id := range []string{"%1", "%2", "%3"} {
		w.terms[id] = &tracked{term: Terminal{ID: id, CWD: "/tmp", Status: Status{State: "working"}}}
	}
	w.terms["%2"].term.State = "shell"
	u := newUI(w)
	u.key(tea.KeyMsg{Type: tea.KeyDown})
	u.key(tea.KeyMsg{Type: tea.KeyShiftUp})
	u.rebuild()
	if u.rows[0].id != "%3" || u.selected().id != "%3" || w.active != "%1" {
		t.Fatal(u.rows, u.selected(), w.active)
	}
	s, err := w.p.readSession()
	if err != nil || s.Panes[0].AgentRank != 2 || s.Panes[2].AgentRank != 1 {
		t.Fatal(s, err)
	}
	u.key(tea.KeyMsg{Type: tea.KeyShiftUp})
	u.key(tea.KeyMsg{Type: tea.KeyShiftDown})
	if u.cursor != 1 || u.selected().id != "%3" || u.rows[0].id != "%1" {
		t.Fatal(u.rows, u.selected())
	}
}
