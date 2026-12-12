package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestImagePreference(t *testing.T) {
	p := runtimePaths{config: t.TempDir()}
	w := newWorkspace(p, "%0")
	w.width = 28
	u := newUI(w)
	u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	check := func(system bool, label string) {
		t.Helper()
		saved, err := loadPreference(p.systemViewerPath(), false)
		if err != nil || saved != system || w.snapshot().SystemViewer != system || !strings.Contains(u.View(), label) {
			t.Fatalf("want %s, saved=%v, err=%v", label, saved, err)
		}
	}
	check(false, "Images: Auto")
	u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	check(true, "Images: System")
	u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, Y: 3})
	check(false, "Images: Auto")
	if u.reveal || !u.agentBell {
		t.Fatal("changing image preference changed another setting")
	}
}

func TestCodexImagePanel(t *testing.T) {
	const unavailable = "Image preview unavailable in this terminal"
	const tab = "samp…t.png ×             +  ›"
	screen := " " + tab + "\n PNG · 400 × 250\n " + unavailable + "\n\n\n\n esc close · c copy path\n p show path · ←/→ tabs"
	revealed := " " + tab + "\n\n File path\n\n /tmp/project/\n sample screenshot.png\n\n p/esc hide path · c copy path"
	for _, prefix := range []string{"", "  文 /other.png │"} {
		panel := func(text string) []string {
			return documentPanel(prefix + strings.ReplaceAll(text, "\n", "\n"+prefix))
		}
		native := panel(strings.Replace(screen, unavailable, "", 1))
		if imageTab(native, false) != "" || imageTab(native, true) != tab {
			t.Fatal("native preview must stay in Codex unless the user requests the system viewer")
		}
		if imageTab(panel(screen), false) != tab || imageTab(panel(screen), true) != tab {
			t.Fatal("missed unavailable image")
		}
		if got := revealedPath(panel(revealed), tab); got != "/tmp/project/sample screenshot.png" {
			t.Fatal(got)
		}
		if revealedPath(panel(revealed), "other tab") != "" {
			t.Fatal("accepted a different document")
		}
		for _, text := range []string{
			"click /tmp/sample.png",
			strings.Replace(screen, "p show path", "focus sidebar", 1),
			strings.Replace(screen, "PNG · 400 × 250", "Opening…", 1),
			revealed,
		} {
			if imageTab(panel(text), true) != "" {
				t.Fatalf("unexpected image action for %q", text)
			}
		}
	}
}

func TestImageViewer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	write := func(name, data string, mode os.FileMode) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const png = "\x89PNG\r\n\x1a\n"
	path := write("sample $(example); 'image'.PNG", png, 0600)
	link := filepath.Join(dir, "link.png")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	write("xdg-open", "#!/bin/sh\n", 0700)
	cmd, err := imageViewer(path)
	if err != nil || len(cmd.Args) != 2 || cmd.Args[1] != path {
		t.Fatal("expected a single literal path", cmd, err)
	}
	for _, bad := range []string{
		"https://example.org/test.png", "file:///tmp/file.png", "relative.png", dir, link,
		write("danger.png", png, 0700), write("wrong.png", "text", 0600),
		write("wrong.jpg", png, 0600), write("file.desktop", png, 0600),
	} {
		if _, err := imageViewer(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if runtime.GOOS != "darwin" {
		t.Setenv("PATH", t.TempDir())
		if _, err := imageViewer(path); err == nil {
			t.Fatal("missing image launcher")
		}
	}
	if runtime.GOOS == "linux" {
		t.Setenv("PATH", dir)
		t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
		write("wslpath", "#!/bin/sh\nprintf '%s' \"$2\"\n", 0700)
		write("powershell.exe", "#!/bin/sh\n/bin/cat\n", 0700)
		cmd, err := imageViewer(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := cmd.Output()
		if err != nil || string(got) != path || strings.Contains(strings.Join(cmd.Args, " "), path) {
			t.Fatalf("expected a literal filename on standard input, got %q, %v", got, err)
		}
	}
}
