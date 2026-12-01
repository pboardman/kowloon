package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestThemeColorSetting(t *testing.T) {
	w := newWorkspace(runtimePaths{config: t.TempDir()}, "%0")
	w.width = 40
	w.terms["%1"] = &tracked{term: Terminal{
		ID: "%1", Checkout: Checkout{Repo: "/src/demo", Path: "/trees/topic"}, Status: Status{State: "working"},
	}}
	u := newUI(w)
	typeText := func(s string) { u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}) }
	key := func(k tea.KeyType) { u.key(tea.KeyMsg{Type: k}) }

	typeText("s")
	if !strings.Contains(u.View(), "Theme color: #8EBAB0") {
		t.Fatal(u.View())
	}
	u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, Y: 2})
	key(tea.KeyCtrlU)
	typeText("#notRGB")
	key(tea.KeyEnter)
	if u.mode != "color" || u.notice == "" || u.entry != "#notRGB" || u.themeColor != defaultThemeColor {
		t.Fatalf("invalid color: mode=%q input=%q notice=%q", u.mode, u.entry, u.notice)
	}
	key(tea.KeyCtrlU)
	typeText("12abEF")
	key(tea.KeyEnter)
	if u.mode != "settings" || !strings.Contains(u.View(), "Theme color: #12ABEF") {
		t.Fatal(u.View())
	}
	u = newUI(w)
	rgb := "\x1b[38;2;18;171;239m"
	if view := u.View(); !strings.Contains(view, rgb+" KOWLOON") || !strings.Contains(view, "▾ "+rgb+"demo"+title) {
		t.Fatal(view)
	}
	key(tea.KeyF12)
	if view := u.View(); !strings.Contains(view, "topic ("+rgb+"demo"+blue+")") {
		t.Fatal(view)
	}
	typeText("s")
	typeText("t")
	key(tea.KeyCtrlU)
	key(tea.KeyEsc)
	if u.mode != "settings" || u.themeColor.hex() != "#12ABEF" {
		t.Fatal(u.View())
	}
	typeText("t")
	key(tea.KeyCtrlU)
	key(tea.KeyEnter)
	if got := newUI(w).View(); !strings.Contains(got, "\x1b[38;2;142;186;176mdemo") {
		t.Fatal(got)
	}
}
