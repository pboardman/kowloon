package app

import (
	_ "embed"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

//go:embed images.conf
var imageConfig string

type previewResult struct {
	wait tea.Cmd
	id   string
	err  error
}

// Codex keeps Markdown destinations private. Read its focused document panel,
// never the link label or a filename elsewhere in the conversation.
func documentPanel(screen string) []string {
	lines := strings.Split(screen, "\n")
	if len(lines) < 7 {
		return nil
	}
	// Narrow terminals show the document alone. Wider ones have a divider.
	if left, _, ok := strings.Cut(lines[0], "│"); ok {
		col := ansi.StringWidth(left)
		for i, line := range lines {
			right, ok := strings.CutPrefix(ansi.TruncateLeft(line, col, ""), "│")
			if !ok {
				return nil
			}
			lines[i] = right
		}
	}
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, " ")
	}
	return lines
}

var imageDimensions = regexp.MustCompile(`^(PNG|JPG|JPEG|GIF|WEBP) · [0-9]+ × [0-9]+$`)

func imageTab(panel []string, system bool) string {
	if len(panel) < 7 || !strings.Contains(panel[0], "×") {
		return ""
	}
	footer := strings.Join(panel[len(panel)-2:], " ")
	// Codex hides these shortcuts when the composer owns the keyboard.
	if !strings.Contains(footer, "p show path") || !strings.Contains(footer, "esc close") {
		return ""
	}
	row := 1
	if strings.HasPrefix(panel[row], "Snapshot") {
		row++
	}
	if !imageDimensions.MatchString(panel[row]) || (!system && !strings.HasPrefix(panel[row+1], "Image preview unavailable")) {
		return ""
	}
	return panel[0]
}

func revealedPath(panel []string, tab string) string {
	if len(panel) < 7 || panel[0] != tab || panel[2] != "File path" || !strings.HasPrefix(panel[len(panel)-1], "p/esc hide path") {
		return ""
	}
	return strings.Join(panel[4:len(panel)-1], "")
}

// Recheck the foreground process and pane at each step. A user can switch
// windows, enter copy mode, or exit Codex while the document loads.
const activeCodex = "#{&&:#{&&:#{pane_active},#{window_active}}," +
	"#{&&:#{&&:#{alternate_on},#{==:#{pane_in_mode},0}}," +
	"#{||:#{==:#{pane_current_command},codex},#{m:* _codex *,#{pane_start_command}}}}}"

func (p runtimePaths) codexPanel(id string) []string {
	screen, err := p.tm("if-shell", "-F", "-t", id, activeCodex, "capture-pane -p -t "+id)
	if err != nil {
		return nil
	}
	return documentPanel(screen)
}

func previewCommand(p runtimePaths, id string, system, manual bool) tea.Cmd {
	return func() tea.Msg {
		wait, err := p.openPreview(id, system, manual)
		return previewResult{wait, id, err}
	}
}

func (p runtimePaths) openPreview(id string, system, manual bool) (tea.Cmd, error) {
	// Wait for the click to resolve and the image decoder to paint the tab.
	if !manual {
		time.Sleep(260 * time.Millisecond)
	}
	tab := imageTab(p.codexPanel(id), system || manual)
	if tab == "" {
		if manual {
			return nil, errors.New("Focus a Codex image first")
		}
		return nil, nil
	}
	if _, err := p.tm("if-shell", "-F", "-t", id, activeCodex, "send-keys -t "+id+" p"); err != nil {
		return nil, err
	}
	for range 12 {
		time.Sleep(25 * time.Millisecond)
		path := revealedPath(p.codexPanel(id), tab)
		if path == "" {
			continue
		}
		cmd, err := imageViewer(path)
		if err == nil {
			err = cmd.Start()
		}
		// Dismiss the path overlay. Leave the preview available on failure.
		keys := "Escape"
		if err == nil && !manual {
			keys = "p Escape"
		}
		p.tm("if-shell", "-F", "-t", id, activeCodex, "send-keys -t "+id+" "+keys)
		if err != nil {
			return nil, err
		}
		// Some Linux launchers wait until the viewer window closes. Allow
		// another click as soon as the path overlay is dismissed.
		return func() tea.Msg {
			if cmd.Wait() != nil {
				return viewerFailure(id)
			}
			return nil
		}, nil
	}
	return nil, errors.New("Cannot read image path")
}

type viewerFailure string

var imageTypes = map[string]string{
	".png": "image/png", ".jpeg": "image/jpeg", ".jpg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp",
}

func imageViewer(path string) (*exec.Cmd, error) {
	invalid := errors.New("Invalid local image")
	if !filepath.IsAbs(path) || strings.HasPrefix(path, "//") || clean(path) != path {
		return nil, invalid
	}
	mime := imageTypes[strings.ToLower(filepath.Ext(path))]
	if mime == "" {
		return nil, invalid
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, invalid
	}
	// Windows drives mounted by WSL often report every file as executable.
	windows := runtime.GOOS == "linux" && os.Getenv("WSL_DISTRO_NAME") != ""
	if info.Mode()&0111 != 0 && !(windows && strings.HasPrefix(path, "/mnt/")) {
		return nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	header, err := io.ReadAll(io.LimitReader(f, 512))
	if err != nil || http.DetectContentType(header) != mime {
		return nil, invalid
	}
	if runtime.GOOS == "darwin" {
		return exec.Command("/usr/bin/open", path), nil
	}
	if windows {
		if bin, err := exec.LookPath("powershell.exe"); err == nil {
			// Backslashes and colons in Linux filenames change meaning on Windows.
			if strings.ContainsAny(path, `\:`) {
				return nil, invalid
			}
			winPath, err := command("", nil, "wslpath", "-w", path)
			if err != nil {
				return nil, err
			}
			// Keep the filename out of PowerShell source, including quotes and $().
			const open = `[Console]::InputEncoding = [Text.Encoding]::UTF8; Invoke-Item -LiteralPath ([Console]::In.ReadToEnd()) -ErrorAction Stop`
			cmd := exec.Command(bin, "-NoProfile", "-NonInteractive", "-Command", open)
			cmd.Stdin = strings.NewReader(winPath)
			return cmd, nil
		}
	}
	if bin, err := exec.LookPath("xdg-open"); err == nil {
		return exec.Command(bin, path), nil
	}
	if bin, err := exec.LookPath("gio"); err == nil {
		return exec.Command(bin, "open", path), nil
	}
	return nil, errors.New("Install xdg-open or gio")
}
