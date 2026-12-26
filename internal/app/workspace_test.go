package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// Exercise the exact same subprocess entry points as the installed binary.
func TestMain(m *testing.M) {
	if os.Getenv("KOWLOON_TEST_AGENT") == "1" {
		if name := filepath.Base(os.Args[0]); name == "codex" || name == "claude" {
			runTestAgent(name, os.Args[1:])
			return
		}
	}
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "_") {
		if os.Args[1] == "_test_cli" {
			os.Args = os.Args[1:]
		}
		Main()
		return
	}
	os.Exit(m.Run())
}

func TestStatusFragments(t *testing.T) {
	stream := "unrelated\x1b]0;title\x07\x1b]7501;state=working:app=codex\x1b\\noise\x1b]7501;state=blocked:app=codex:kind=question\x07\x1b]7501;state=blocked:app=codex:kind=permission\x1b\\\x1b]7501;state=error:app=other\x07\x1b]7501;state=clear\x1b\\"
	for size := 1; size <= len(stream); size++ {
		var p statusParser
		var got []string
		for i := 0; i < len(stream); i += size {
			p.feed([]byte(stream[i:min(i+size, len(stream))]), func(e statusEvent) { got = append(got, e.State+"/"+e.Reason) })
		}
		if !slices.Equal(got, []string{"working/", "waiting/question", "blocked/permission", "shell/"}) {
			t.Fatalf("chunk %d: %v", size, got)
		}
	}
}
func TestUnbornWorktree(t *testing.T) {
	repo := t.TempDir()
	base := t.TempDir()
	if _, err := git(repo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	tree, err := createTree(base, repo, "topic/one")
	if err != nil {
		t.Fatal(err)
	}
	if tree.Repo != repo || tree.Branch != "topic/one" {
		t.Fatal(tree)
	}
	retry, err := createTree(base, repo, "topic/one")
	if err != nil || retry != tree {
		t.Fatal(retry, err)
	}
	if _, err := createTree(base, repo, "../outside"); err == nil {
		t.Fatal("accepted invalid branch")
	}
}

func TestStateHistory(t *testing.T) {
	w := &workspace{terms: map[string]*tracked{"%1": {}}, changed: make(chan struct{})}
	for _, s := range []string{"working", "waiting", "working", "done"} {
		w.applyEvent(statusEvent{Pane: "%1", State: s, Reason: ""})
	}
	rev := uint64(1)
	result, err := w.wait(context.Background(), waitArgs{ID: "%1", States: []string{"waiting"}, After: &rev})
	if err != nil || !result.Matched || result.Status.Revision != 2 {
		t.Fatal(result, err)
	}
}

func TestBellSetting(t *testing.T) {
	p := runtimePaths{config: t.TempDir()}
	w := newWorkspace(p, "%0")
	w.terms["%1"] = &tracked{term: Terminal{ID: "%1"}}
	w.width = 30
	u := newUI(w)
	u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})

	check := func(enabled bool, label string) {
		t.Helper()
		saved, err := p.loadAgentBell()
		if err != nil || saved != enabled || w.snapshot().AgentBell != enabled || !strings.Contains(u.View(), label) {
			t.Fatalf("expected %s, saved=%v, err=%v", label, saved, err)
		}
	}
	check(true, "Agent bell: On")
	u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")})
	check(false, "Agent bell: Off")
	if w.applyEvent(statusEvent{Pane: "%1", State: "blocked", Reason: "permission"}) || w.snapshot().Terminals[0].State != "blocked" {
		t.Fatal("muting the bell must still record the blocked transition")
	}
	u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, Y: 1})
	check(true, "Agent bell: On")
	if w.applyEvent(statusEvent{Pane: "%1", State: "blocked", Reason: "permission"}) || !w.applyEvent(statusEvent{Pane: "%1", State: "done", Reason: ""}) {
		t.Fatal("enabling the bell must ring only for new transitions")
	}
}

func TestAttentionBellTransitions(t *testing.T) {
	w := newWorkspace(runtimePaths{}, "%0")
	w.terms["%1"] = &tracked{term: Terminal{ID: "%1"}}
	w.terms["%2"] = &tracked{term: Terminal{ID: "%2"}}
	for _, tc := range []struct {
		pane, state, reason string
		ring                bool
	}{
		{"%1", "starting", "", false},
		{"%1", "idle", "", false},
		{"%1", "working", "", false},
		{"%1", "waiting", "question", true},
		{"%1", "waiting", "question", false},
		{"%2", "waiting", "question", true},
		{"%1", "blocked", "permission", true},
		{"%1", "blocked", "auth", true},
		{"%1", "blocked", "", true},
		{"%1", "error", "", true},
		{"%1", "done", "", true},
		{"%1", "done", "", false},
		{"%1", "working", "", false},
		{"%1", "done", "", true},
		{"%1", "shell", "", false},
		{"%1", "exited", "", false},
		{"%1", "error", "", false},
		{"%missing", "done", "", false},
	} {
		e := statusEvent{Pane: tc.pane, State: tc.state, Reason: tc.reason}
		if ring := w.applyEvent(e); ring != tc.ring {
			t.Errorf("%+v: rang %t, want %t", e, ring, tc.ring)
		}
	}
}
func TestMCPAuth(t *testing.T) {
	w := &workspace{key: strings.Repeat("k", 64)}
	h := w.handler()
	for _, tc := range []struct {
		auth, origin, host string
		want               int
	}{
		{"", "", "localhost:9417", 401},
		{"", "", "10.0.1.2:9417", 401},
		{"Bearer bad", "", "10.0.1.2:9417", 401},
		{"Bearer " + w.key, "http://foreign.test", "10.0.1.2:9417", 403},
		{"Bearer " + w.key, "", "desktop.lan:9417", 200},
		{"Bearer " + w.key, "", "10.0.1.2:9417", 200},
		{"Bearer " + w.key, "", "[fd00::2]:9417", 200},
		{"Bearer " + w.key, "", "127.0.0.1:9417", 200},
	} {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`))
		r.Host = tc.host
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Authorization", tc.auth)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, r)
		if rw.Code != tc.want {
			t.Fatalf("%s got %d: %s", tc.host, rw.Code, rw.Body.String())
		}
	}
}

func TestRepositoryTerminalAlignment(t *testing.T) {
	repo := Checkout{Repo: "/src/kowloon", Path: "/src/kowloon", Branch: "main"}
	tree := Checkout{Repo: repo.Path, Path: "/trees/topic", Branch: "topic"}
	s := Snapshot{Active: "%2", Checkouts: []Checkout{repo, tree}, Terminals: []Terminal{
		{ID: "%1", Checkout: repo, Program: "bash", Status: Status{State: "shell"}},
		{ID: "%2", Checkout: repo, Program: "codex", Status: Status{State: "working"}, Title: "Review tests | kowloon"},
		{ID: "%3", Checkout: tree, Program: "fish", Status: Status{State: "shell"}},
		{ID: "%4", Checkout: tree, Program: "codex", Status: Status{State: "blocked", Reason: "permission"}},
	}}
	rows := repositoryRows(s)
	if got, want := rows[0].renderLabel(themeRed), "▾ "+themeRed+"kowloon"+title+"  · main"; got != want {
		t.Fatalf("repository header = %q, want %q", got, want)
	}
	var labels []string
	for _, r := range rows {
		if r.id != "" {
			labels = append(labels, r.renderLabel(themeRed))
		}
	}
	want := []string{"     bash", "›  ● CO · Review tests", "       fish", "     ! CO"}
	if !slices.Equal(labels, want) {
		t.Fatalf("rendered terminal rows:\n%s", strings.Join(labels, "\n"))
	}
}

func TestAgentModeRows(t *testing.T) {
	w := newWorkspace(runtimePaths{}, "%0")
	repo := Checkout{Repo: "/src/kowloon", Path: "/src/kowloon", Branch: "main"}
	tree := Checkout{Repo: repo.Repo, Path: "/trees/queue", Branch: "feat/queue"}
	for i, state := range states {
		id := fmt.Sprintf("%%%d", i+1)
		w.terms[id] = &tracked{term: Terminal{ID: id, Checkout: repo, Status: Status{State: state}}}
	}
	w.active = "%4"
	w.terms[w.active].term.Checkout = tree
	w.terms[w.active].term.Title = "Review tests | queue"
	u := newUI(w)
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")}
	u.key(toggle)
	if !u.agentMode || u.selected().id != w.active || len(u.rows) != len(states)-2 {
		t.Fatalf("agent mode selection: %+v", u.rows)
	}
	for i, r := range u.rows {
		term := w.terms[r.id].term
		icon, _ := badge(term)
		wantName := "kowloon"
		if term.Checkout == tree {
			wantName = "queue (kowloon)"
		}
		if r.id != fmt.Sprintf("%%%d", i+2) || r.path != term.Checkout.Path || !strings.HasSuffix(ansi.Strip(r.renderLabel(themeRed)), icon+" "+wantName) || strings.TrimSpace(r.detail) != term.Checkout.Branch {
			t.Fatalf("agent row: %+v", r)
		}
		if strings.Contains(r.renderLabel(themeRed), r.id) || !strings.Contains(r.renderLabel(themeRed), themeRed+"kowloon"+r.style) {
			t.Fatalf("unexpected repository label: %q", r.renderLabel(themeRed))
		}
	}
	w.terms["%2"].term.State = "shell"
	w.terms[w.active].term.State = "done"
	u.rebuild()
	if u.selected().id != w.active || !strings.Contains(ansi.Strip(u.selected().renderLabel(themeRed)), "✓ queue (kowloon)") || u.rows[0].id == "%2" {
		t.Fatal(u.rows)
	}
	u.key(toggle)
	if u.agentMode || u.selected().id != w.active || u.rows[0].id != "" {
		t.Fatal(u.rows)
	}
}

func TestRenameTerminalInBothModes(t *testing.T) {
	w := newWorkspace(runtimePaths{config: t.TempDir()}, "%0")
	w.instance, w.active, w.width = "test", "%2", 60
	repo := Checkout{Repo: "/src/kowloon", Path: "/src/kowloon", Branch: "main"}
	for _, id := range []string{"%1", "%2"} {
		w.terms[id] = &tracked{term: Terminal{ID: id, CWD: repo.Path, Checkout: repo, Program: "codex", Title: "Review | kowloon", Status: Status{State: "working"}}}
	}
	u := newUI(w)
	openRename := func() {
		t.Helper()
		u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("m")})
		i := slices.Index(u.choices(), "Rename terminal")
		if i < 0 {
			t.Fatal(u.choices())
		}
		box := u.menuBounds()
		u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: box.x + box.border, Y: box.y + box.border + i - box.first})
		if u.mode != "rename" {
			t.Fatal(u.mode)
		}
	}
	openRename()
	u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Fix login")})
	u.key(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(ansi.Strip(u.View()), "CO · Fix login") || w.terms["%1"].term.Name != "" {
		t.Fatal(u.View())
	}
	saved, err := w.p.readSession()
	if err != nil || len(saved.Panes) != 2 || saved.Panes[1].Name != "Fix login" {
		t.Fatal(saved, err)
	}
	u.key(tea.KeyMsg{Type: tea.KeyF12})
	if !strings.Contains(u.View(), defaultThemeColor.foreground()+"kowloon"+blue+" · Fix login") {
		t.Fatal(u.View())
	}
	openRename()
	if u.entry != "Fix login" {
		t.Fatal(u.entry)
	}
	u.key(tea.KeyMsg{Type: tea.KeyCtrlU})
	u.key(tea.KeyMsg{Type: tea.KeyEsc})
	if w.terms[w.active].term.Name != "Fix login" {
		t.Fatal("cancel cleared the name")
	}
	openRename()
	u.key(tea.KeyMsg{Type: tea.KeyCtrlU})
	u.key(tea.KeyMsg{Type: tea.KeyEnter})
	if got := strings.Count(ansi.Strip(u.View()), "kowloon · Review"); got != 2 {
		t.Fatalf("expected two agents with the same label, got %d", got)
	}
}

func TestRenameWorktreeInAgentMode(t *testing.T) {
	w := newWorkspace(runtimePaths{config: t.TempDir()}, "%0")
	w.instance, w.active, w.width = "test", "%1", 60
	tree := Checkout{Repo: "/src/kowloon", Path: "/trees/queue", Branch: "feat/queue"}
	w.terms[w.active] = &tracked{term: Terminal{ID: w.active, Checkout: tree, Program: "codex", Title: "Review tests | queue", Status: Status{State: "working"}}}
	u := newUI(w)
	u.key(tea.KeyMsg{Type: tea.KeyF12})
	for _, name := range []string{"Fix login", ""} {
		u.menu(u.selected())
		u.action(slices.Index(u.choices(), "Rename terminal"))
		u.key(tea.KeyMsg{Type: tea.KeyCtrlU})
		u.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)})
		u.key(tea.KeyMsg{Type: tea.KeyEnter})
		want := "Fix login (kowloon)"
		if name == "" {
			want = "queue (kowloon)"
		}
		if got := ansi.Strip(u.selected().renderLabel(themeRed)); !strings.HasSuffix(got, "● "+want) {
			t.Fatalf("renamed worktree row = %q, want suffix %q", got, want)
		}
	}
}

func TestModeSwitchHighlightsOpenTerminal(t *testing.T) {
	for _, state := range []string{"idle", "shell"} {
		t.Run(state, func(t *testing.T) {
			w := newWorkspace(runtimePaths{}, "%0")
			for i, name := range []string{"kowloon", "speedengine"} {
				id := fmt.Sprintf("%%%d", i+1)
				path := "/src/" + name
				w.terms[id] = &tracked{term: Terminal{ID: id, Checkout: Checkout{Repo: path, Path: path}, Status: Status{State: "idle"}}}
			}
			w.active = "%2"
			w.terms[w.active].term.State = state
			u := newUI(w)
			toggle := tea.KeyMsg{Type: tea.KeyF12}
			u.key(toggle)
			u.key(tea.KeyMsg{Type: tea.KeyUp})
			u.rebuild() // A normal refresh must preserve keyboard browsing.
			if u.selected().id != "%1" {
				t.Fatal("lost browsing position", u.selected())
			}
			u.key(toggle)
			if w.active != "%2" || u.selected().id != w.active {
				t.Fatalf("open %s, highlighted %+v", w.active, u.selected())
			}
			if state == "idle" {
				u.key(tea.KeyMsg{Type: tea.KeyUp})
				u.key(tea.KeyMsg{Type: tea.KeyUp})
				if u.selected().id != "%1" {
					t.Fatal("expected inactive terminal", u.selected())
				}
				w.setAgentMode(true) // MCP changes the mode before the next UI refresh.
				u.rebuild()
				if u.selected().id != w.active {
					t.Fatal("agent view highlighted", u.selected())
				}
			}
		})
	}
}

func TestSidebarFocus(t *testing.T) {
	const highlight = "\x1b[48;5;237m"
	u := &ui{width: 28, height: 15, themeColor: 0x12abef, agentMode: true, cursor: 1, rows: []row{
		{prefix: "› ", label: "open terminal"},
		{repo: "demo", label: " · Review", detail: "    main"},
	}}
	u.focused = true
	lines := strings.Split(u.View(), "\n")
	if lines[1] != u.themeColor.foreground()+strings.Repeat("━", u.width)+reset {
		t.Fatalf("focused bar: %q", lines[1])
	}
	if strings.Contains(lines[3], highlight) || !strings.Contains(lines[3], "› open terminal") {
		t.Fatalf("open terminal: %q", lines[3])
	}
	for _, y := range []int{4, 5} {
		if !strings.Contains(lines[y], highlight) || ansi.StringWidth(lines[y]) != u.width {
			t.Fatalf("selected row: %q", lines[y])
		}
	}
	u.focused = false
	view := u.View()
	if strings.Contains(view, highlight) || !strings.Contains(view, muted+strings.Repeat("─", u.width)) ||
		!strings.Contains(view, "› open terminal") || u.cursor != 1 {
		t.Fatalf("unfocused sidebar: %q", view)
	}
}

func TestAgentBranchSelectionAfterScroll(t *testing.T) {
	u := &ui{height: 10, width: 28, agentMode: true, rows: []row{
		{id: "%1", path: "/one", label: "one", detail: "    main"},
		{id: "%2", path: "/two", label: "two"},
		{id: "%3", path: "/three", label: "three", detail: "    topic"},
	}}
	u.key(tea.KeyMsg{Type: tea.KeyDown})
	u.key(tea.KeyMsg{Type: tea.KeyDown})
	lines := strings.Split(u.View(), "\n")
	if u.offset != 1 || !strings.Contains(lines[3], "two") || !strings.Contains(lines[4], "three") || !strings.Contains(lines[5], "topic") {
		t.Fatal(lines)
	}
	for _, y := range []int{4, 5} {
		u.mode = ""
		u.cursor = 1
		u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonRight, Y: y})
		if u.mode != "menu" || u.id != "%3" || u.selected().id != "%3" {
			t.Fatalf("line %d selected %q", y, u.id)
		}
	}
}

func TestSidebarShortcuts(t *testing.T) {
	for _, tc := range []struct {
		width int
		want  []string
	}{
		{28, []string{" n New         m Actions", " a Agents      w Worktree", " s Settings"}},
		{22, []string{" n New      m Actions", " a Agents   w Worktree", " s Settings"}},
		{12, []string{" n New", " m Actions", " a Agents", " w Worktree", " s Settings"}},
	} {
		u := newUI(newWorkspace(runtimePaths{}, "%0"))
		u.width = tc.width
		u.notice = "Saved"
		lines := strings.Split(ansi.Strip(u.View()), "\n")
		top := len(lines) - len(tc.want)
		if lines[top-1] != " Saved" || !slices.Equal(lines[top:], tc.want) {
			t.Fatalf("width %d: %q", u.width, lines[top-1:])
		}
		for i, line := range tc.want {
			if x := strings.Index(line, "Agents"); x >= 0 {
				u.mouse(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: x, Y: top + i})
				got := strings.Split(ansi.Strip(u.View()), "\n")[top+i]
				if !u.agentMode || strings.Index(got, "Repos") != x || strings.Index(got, "Worktree") != strings.Index(line, "Worktree") {
					t.Fatalf("width %d after toggle: %q", u.width, got)
				}
			}
		}
	}
}

func TestLiveWorkspace(t *testing.T) {
	if os.Getenv("KOWLOON_INTEGRATION") != "1" {
		t.Skip("set KOWLOON_INTEGRATION=1 for a real tmux server")
	}
	// Use a short socket path. Everything, including the tmux session, belongs to this test.
	base, err := os.MkdirTemp("", "kw.#{pane_id}-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(base)
	for k, v := range map[string]string{"XDG_RUNTIME_DIR": base, "XDG_CONFIG_HOME": base + "/config", "XDG_DATA_HOME": base + "/data", "HOME": base, "SHELL": "/bin/sh", "TERM": "xterm-256color", "CODEX_HOME": base + "/codex", "TMUX": "", "TMUX_PANE": ""} {
		t.Setenv(k, v)
	}
	var releaseModel func()
	if os.Getenv("KOWLOON_TEST_CODEX") == "1" {
		if err := os.Mkdir(filepath.Join(base, "codex"), 0700); err != nil {
			t.Fatal(err)
		}
		releaseModel = startTestModel(t, base)

	}
	p, err := paths()
	if err != nil {
		t.Fatal(err)
	}
	setBind := func(host string) {
		t.Helper()
		cfg, err := json.Marshal(listenerConfig{Bind: host, Port: 0})
		if err != nil {
			t.Fatal(err)
		}
		if err := writePrivate(filepath.Join(p.config, "config.json"), cfg); err != nil {
			t.Fatal(err)
		}
	}
	setBind("127.0.0.1")
	repo := base + "/a repository"
	if err = os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "--allow-empty", "-m", "initial"}} {
		if _, err = git(repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	defer p.tm("kill-server")
	t.Chdir(repo)
	if err = dispatch([]string{"--detach"}); err != nil {
		t.Fatal(err)
	}
	// The default must reject connections via a LAN address even with a valid key.
	readEndpoint := func() *url.URL {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(p.dir, "endpoint"))
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(string(raw))
		if err != nil || u.Scheme != "http" || u.Path != "/mcp" {
			t.Fatalf("invalid endpoint %q: %v", raw, err)
		}
		return u
	}
	if u := readEndpoint(); u.Hostname() != "127.0.0.1" {
		t.Fatalf("default endpoint = %s", u)
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		ip, _, err := net.ParseCIDR(addr.String())
		if err != nil || ip.To4() == nil || !ip.IsGlobalUnicast() {
			continue
		}
		port := readEndpoint().Port()
		if conn, err := net.DialTimeout("tcp4", net.JoinHostPort(ip.String(), port), time.Second); err == nil {
			conn.Close()
			t.Fatal("default listener accepted a LAN connection")
		}
		setBind(ip.String())
		if err := dispatch([]string{"--restart"}); err != nil {
			t.Fatal(err)
		}
		if u := readEndpoint(); u.Hostname() != ip.String() {
			t.Fatalf("interface endpoint = %s", u)
		}
		if err := callRunning(p, "save_session", noArgs{}); err != nil {
			t.Fatal(err)
		}
		break
	}
	setBind("0.0.0.0")
	if err := dispatch([]string{"--restart"}); err != nil {
		t.Fatal(err)
	}
	if readEndpoint().Hostname() != "127.0.0.1" {
		t.Fatal("wildcard listener did not publish a usable local endpoint")
	}
	setBind("127.0.0.1")
	if err := dispatch([]string{"--restart"}); err != nil {
		t.Fatal(err)
	}

	k, err := secret(p)
	if err != nil {
		t.Fatal(err)
	}
	tool := func(name string, args any, out any) {
		t.Helper()
		endpoint, err := os.ReadFile(filepath.Join(p.dir, "endpoint"))
		if err != nil {
			t.Fatal(err)
		}
		msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		req, err := http.NewRequest("POST", string(endpoint), strings.NewReader(string(msg)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+k)
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var reply struct {
			Result struct {
				Structured json.RawMessage `json:"structuredContent"`
				IsError    bool
				Content    json.RawMessage
			}
			Error json.RawMessage
		}
		if err = json.NewDecoder(resp.Body).Decode(&reply); err != nil || reply.Error != nil || reply.Result.IsError {
			if id, ok := args.(termArgs); ok {
				view, _ := p.tm("capture-pane", "-p", "-t", id.ID, "-S", "-100")
				t.Log(view)
			}
			t.Fatalf("%s HTTP %d: %v %s %s", name, resp.StatusCode, err, reply.Error, reply.Result.Content)
		}
		if out != nil {
			if err = json.Unmarshal(reply.Result.Structured, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var s Snapshot
	tool("list_workspace", noArgs{}, &s)
	if s.Active != "" || len(s.Terminals) != 0 || len(s.Checkouts) != 0 {
		t.Fatalf("pathless startup from a Git repository opened a terminal: %+v", s)
	}
	// Directory creation, Git initialization and reuse through the public HTTP tools.
	plain := filepath.Join(base, "new", "plain.workspace")
	var opened, reopened Terminal
	tool("create_or_open_workspace", createWorkspaceArgs{Path: plain}, &opened)
	if _, err := os.Stat(filepath.Join(plain, ".git")); !os.IsNotExist(err) {
		t.Fatal("unexpected Git initialization", err)
	}
	tool("create_or_open_workspace", createWorkspaceArgs{Path: plain, InitGit: true}, &reopened)
	if reopened.ID != opened.ID || reopened.Checkout.Branch == "" {
		t.Fatal(opened, reopened)
	}
	sub := filepath.Join(plain, "subdir")
	tool("create_or_open_workspace", createWorkspaceArgs{Path: sub, InitGit: true}, &reopened)
	if reopened.Checkout.Path != plain {
		t.Fatal("initialized nested repository", reopened)
	}
	tool("close_terminal", termArgs{reopened.ID}, nil)
	tool("close_terminal", termArgs{opened.ID}, nil)
	if err = dispatch([]string{"--detach", "."}); err != nil {
		t.Fatal(err)
	}
	tool("list_workspace", noArgs{}, &s)
	if len(s.Terminals) != 1 || s.Terminals[0].Checkout.Branch != "main" || s.Width >= 60 {
		t.Fatal(s)
	}
	first := s.Active
	var child Terminal
	tool("create_worktree", treeArgs{repo, "feature/test"}, &child)
	if child.Checkout.Repo != repo || child.Checkout.Branch != "feature/test" {
		t.Fatal(child)
	}
	tool("resize_sidebar", widthArgs{35}, nil)
	tool("send_input", inputArgs{ID: child.ID, Text: "printf 'question> '; read answer; printf 'reply=%s\\n' \"$answer\"", Key: "Enter"}, nil)
	tool("send_input", inputArgs{ID: child.ID, Text: "yes", Key: "Enter"}, nil)
	eventually := func(check func() bool) {
		t.Helper()
		until := time.Now().Add(6 * time.Second)
		for time.Now().Before(until) {
			if check() {
				return
			}
			time.Sleep(60 * time.Millisecond)
		}
		t.Fatal("timed out waiting for terminal state")
	}
	eventually(func() bool {
		var view screen
		tool("read_terminal", readArgs{ID: child.ID}, &view)
		return strings.Contains(view.Text, "reply=yes")
	})
	// Attaching from a workspace pane makes tmux resize the workspace to fit
	// inside itself. Reject it before a directory argument opens another pane.
	cli := quote(p.exe) + " _test_cli"
	for i, cmd := range []string{cli, "TMUX= TMUX_PANE= " + cli + " ."} {
		tool("send_input", inputArgs{ID: child.ID, Text: cmd, Key: "Enter"}, nil)
		eventually(func() bool {
			view, _ := p.tm("capture-pane", "-p", "-t", child.ID)
			return strings.Count(view, "\nkowloon: already inside this Kowloon workspace.\n") == i+1
		})
	}
	tool("list_workspace", noArgs{}, &s)
	if s.Active != child.ID || len(s.Terminals) != 2 || s.Width != 35 {
		t.Fatalf("nested attach changed the workspace: %+v", s)
	}
	tool("select_terminal", termArgs{first}, nil)
	// Simulate the documented Codex wire records in an inactive real terminal.
	tool("send_input", inputArgs{ID: child.ID, Text: `sh -c 'printf "\033]7501;state=blocked:app=codex:kind=question\033\\"; read a; printf "\033]7501;state=done:app=codex\033\\"; sleep 1'`, Key: "Enter"}, nil)
	var r waitResult
	tool("wait_for_state", waitArgs{ID: child.ID, States: []string{"waiting"}, After: &child.Revision, Seconds: 3}, &r)
	if !r.Matched || r.Status.Reason != "question" {
		t.Fatal(r)
	}
	tool("send_input", inputArgs{ID: child.ID, Text: "yes", Key: "Enter"}, nil)
	tool("wait_for_state", waitArgs{ID: child.ID, States: []string{"done"}, After: &r.Status.Revision, Seconds: 3}, &r)
	if !r.Matched {
		t.Fatal(r)
	}
	if err = dispatch([]string{"--detach"}); err != nil {
		t.Fatal(err)
	}
	tool("list_workspace", noArgs{}, &s)
	if s.Active != first || len(s.Terminals) != 2 {
		t.Fatalf("pathless reattach changed the workspace: %+v", s)
	}
	if err = start(p, repo, false, false); err != nil {
		t.Fatal(err)
	}
	tool("list_workspace", noArgs{}, &s)
	if len(s.Terminals) != 3 {
		t.Fatal(s)
	}
	// tmux treats a literal %4 in a pipe command as a time format.
	fourth := s.Active
	tool("send_input", inputArgs{ID: fourth, Text: `printf '\033]7501;state=working:app=codex\033\\'`, Key: "Enter"}, nil)
	rev := uint64(1)
	tool("wait_for_state", waitArgs{ID: fourth, States: []string{"working"}, After: &rev, Seconds: 2}, &r)
	if !r.Matched {
		t.Fatal("missing status on later terminal", fourth)
	}
	// Use keyboard input on the real sidebar; both it and the agent screens remain independent.
	side, _ := p.tm("display-message", "-p", "-t", "kowloon:workspace.0", "#{pane_id}")
	for _, target := range []string{side, fourth} {
		if _, err := p.tm("select-pane", "-t", target); err != nil {
			t.Fatal(err)
		}
		eventually(func() bool {
			view, _ := p.tm("capture-pane", "-ep", "-t", side)
			focused := target == side
			return strings.Contains(view, "›") && strings.Contains(view, "━") == focused &&
				strings.Contains(view, "\x1b[48;5;237m") == focused
		})
	}
	p.tm("send-keys", "-t", side, "s")
	eventually(func() bool { v, _ := p.tm("capture-pane", "-p", "-t", side); return strings.Contains(v, "Copy key") })
	p.tm("send-keys", "-t", side, "i")
	eventually(func() bool {
		var state Snapshot
		tool("list_workspace", noArgs{}, &state)
		return state.SystemViewer
	})
	p.tm("send-keys", "-t", side, "r")
	eventually(func() bool { v, _ := p.tm("capture-pane", "-p", "-t", side); return strings.Contains(v, k[:16]) })
	p.tm("send-keys", "-t", side, "c")
	eventually(func() bool { b, _ := p.tm("show-buffer", "-b", "kowloon-key"); return b == k })
	p.tm("send-keys", "-t", side, "Escape")
	// A shell can move to another checkout or switch branches without a UI action.
	tool("send_input", inputArgs{ID: first, Text: "cd " + quote(child.Checkout.Path) + " && git switch -c switched", Key: "Enter"}, nil)
	eventually(func() bool {
		var live Snapshot
		tool("list_workspace", noArgs{}, &live)
		for _, term := range live.Terminals {
			if term.ID == first {
				return term.Checkout.Path == child.Checkout.Path && term.Checkout.Branch == "switched" && live.Width == 35
			}
		}
		return false
	})
	// Launch the installed interactive CLI in a separate terminal.
	if os.Getenv("KOWLOON_TEST_CODEX") == "1" {
		var agent Terminal
		tool("launch_codex", pathArgs{repo}, &agent)
		eventually(func() bool {
			var view screen
			tool("read_terminal", readArgs{ID: agent.ID}, &view)
			return strings.Contains(strings.ToLower(view.Text), "codex")
		})
		tool("set_agent_mode", enabledArgs{Enabled: true}, nil)
		eventually(func() bool {
			view, _ := p.tm("capture-pane", "-p", "-t", side)
			return strings.Contains(view, " AGENTS") && strings.Contains(view, "a repository\n    main") && !strings.Contains(view, "▾")
		})
		testManagedRun(t, tool, agent, releaseModel)
		tool("close_terminal", termArgs{agent.ID}, nil)
		eventually(func() bool {
			view, _ := p.tm("capture-pane", "-p", "-t", side)
			return strings.Contains(view, "No agents running")
		})
		p.tm("send-keys", "-t", side, "a")
		eventually(func() bool {
			var state Snapshot
			tool("list_workspace", noArgs{}, &state)
			return !state.AgentMode
		})
	}
	for _, term := range s.Terminals {
		tool("close_terminal", termArgs{term.ID}, nil)
	}
	tool("list_workspace", noArgs{}, &s)
	if len(s.Terminals) != 0 || len(s.Checkouts) != 0 {
		t.Fatal(s)
	}
	tool("open_repo", pathArgs{repo}, &child)
	if child.Checkout.Path != repo {
		t.Fatal(child)
	}
	// Click + New with a repository selected, then change directory in the new shell.
	click := fmt.Sprintf("\x1b[<0;%d;1M\x1b[<0;%d;1m", s.Width-2, s.Width-2)
	if _, err := p.tm("send-keys", "-t", side, "-l", click); err != nil {
		t.Fatal(err)
	}
	var homeID string
	eventually(func() bool {
		var live Snapshot
		tool("list_workspace", noArgs{}, &live)
		if len(live.Terminals) != 2 || live.Active == child.ID {
			return false
		}
		homeID = live.Active
		actual, err := p.tm("display-message", "-p", "-t", homeID, "#{pane_current_path}")
		return err == nil && actual == base
	})
	project := filepath.Join(base, "another-project")
	if _, err := git(base, "init", "-b", "trunk", project); err != nil {
		t.Fatal(err)
	}
	subdir := filepath.Join(project, "src")
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	tool("send_input", inputArgs{ID: homeID, Text: "cd " + quote(subdir), Key: "Enter"}, nil)
	eventually(func() bool {
		view, _ := p.tm("capture-pane", "-p", "-t", side)
		return strings.Contains(view, "another-project  · trunk") && !strings.Contains(view, "▾ "+filepath.Base(base))
	})
	// A worktree keeps its parent repository open after the main shell exits.
	var worktree Terminal
	tool("create_worktree", treeArgs{repo, "feature/cleanup"}, &worktree)
	exitShell := func(id string) {
		t.Helper()
		tool("send_input", inputArgs{ID: id, Text: "exit", Key: "Enter"}, nil)
		var result waitResult
		tool("wait_for_state", waitArgs{ID: id, States: []string{"exited"}, Seconds: 4}, &result)
		if !result.Matched {
			t.Fatalf("terminal %s did not exit", id)
		}
	}
	exitShell(child.ID)
	eventually(func() bool {
		view, _ := p.tm("capture-pane", "-p", "-t", side)
		return strings.Contains(view, "▾ a repository") && strings.Contains(view, "feature/cleanup")
	})
	exitShell(worktree.ID)
	eventually(func() bool {
		tool("list_workspace", noArgs{}, &s)
		view, _ := p.tm("capture-pane", "-p", "-t", side)
		return s.Active == homeID && len(s.Checkouts) == 1 && s.Checkouts[0].Repo == project && !strings.Contains(view, "▾ a repository")
	})
	inspect := inspectTreeArgs{Path: worktree.Checkout.Path, RequireMergedInto: "main"}
	var report treeInspection
	tool("inspect_worktree", inspect, &report)
	if !report.SafeToRemove || report.MergedInto != "main" || report.Head == "" || len(report.Terminals) != 0 {
		t.Fatal(report)
	}
	remove := removeTreeArgs{Path: report.Path, ExpectedHead: report.Head, RequireMergedInto: "main"}
	tool("remove_worktree", remove, nil)
	if _, err := os.Stat(worktree.Checkout.Path); !os.IsNotExist(err) {
		t.Fatal("worktree still exists", err)
	}
	if _, err := git(repo, "show-ref", "--verify", "refs/heads/feature/cleanup"); err != nil {
		t.Fatal("lost the branch", err)
	}

	// Reuse the branch. An open shell needs explicit permission to close,
	// and Git must be able to remove the worktree before the shell is closed.
	tool("create_worktree", treeArgs{repo, "feature/cleanup"}, &worktree)
	// A just-created pane may still be running the startup gate.
	eventually(func() bool {
		tool("inspect_worktree", inspect, &report)
		return !report.SafeToRemove && slices.Contains(report.Blockers, "open_terminals") && slices.Equal(report.Terminals, []string{worktree.ID})
	})
	if err := callRunning(p, "remove_worktree", remove); err == nil || !strings.Contains(err.Error(), worktree.ID) {
		t.Fatal("expected a live terminal blocker", err)
	}
	inspect.CloseIdleTerminals = true
	tool("send_input", inputArgs{ID: worktree.ID, Text: "sleep 1 &", Key: "Enter"}, nil)
	eventually(func() bool {
		tool("inspect_worktree", inspect, &report)
		return !report.SafeToRemove && slices.Contains(report.Blockers, "busy_terminals")
	})
	eventually(func() bool {
		tool("inspect_worktree", inspect, &report)
		return report.SafeToRemove
	})
	remove.CloseIdleTerminals = true
	remove.ExpectedTerminals = report.Terminals
	var extra Terminal
	tool("new_terminal", pathArgs{remove.Path}, &extra)
	if err := callRunning(p, "remove_worktree", remove); err == nil || !strings.Contains(err.Error(), extra.ID) {
		t.Fatal("expected the new shell to block deletion", err)
	}
	eventually(func() bool {
		tool("inspect_worktree", inspect, &report)
		return report.SafeToRemove && len(report.Terminals) == 2
	})
	remove.ExpectedTerminals = report.Terminals
	if _, err := git(repo, "worktree", "lock", remove.Path); err != nil {
		t.Fatal(err)
	}
	if err := callRunning(p, "remove_worktree", remove); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatal("expected Git to enforce the lock", err)
	}
	if _, err := git(repo, "worktree", "unlock", remove.Path); err != nil {
		t.Fatal(err)
	}
	tool("read_terminal", readArgs{ID: worktree.ID}, nil)
	tool("remove_worktree", remove, nil)
	tool("list_workspace", noArgs{}, &s)
	if s.Active != homeID || slices.ContainsFunc(s.Terminals, func(term Terminal) bool { return slices.Contains(remove.ExpectedTerminals, term.ID) }) {
		t.Fatal(s)
	}
	// The sidebar can stop a busy terminal after confirmation. The same
	// worktree must still refuse removal through MCP.
	tool("create_worktree", treeArgs{repo, "feature/busy"}, &worktree)
	tool("send_input", inputArgs{ID: worktree.ID, Text: "sleep 60", Key: "Enter"}, nil)
	eventually(func() bool {
		view, _ := p.tm("capture-pane", "-p", "-t", side)
		prog, _ := p.tm("display-message", "-p", "-t", worktree.ID, "#{pane_current_command}")
		return prog == "sleep" && strings.Contains(view, "feature/busy")
	})
	remove.Path = worktree.Checkout.Path
	remove.ExpectedTerminals = []string{worktree.ID}
	if err := callRunning(p, "remove_worktree", remove); err == nil || !strings.Contains(err.Error(), "busy_terminals") {
		t.Fatal("MCP must refuse a busy terminal", err)
	}
	if _, err := p.tm("send-keys", "-t", side, "Up", "m", "Down", "Down", "Enter"); err != nil {
		t.Fatal(err)
	}
	eventually(func() bool {
		view, _ := p.tm("capture-pane", "-p", "-t", side)
		return strings.Contains(view, "Stop running programs") && strings.Contains(view, "[y] Force remove")
	})
	if _, err := p.tm("send-keys", "-t", side, "y"); err != nil {
		t.Fatal(err)
	}
	eventually(func() bool {
		tool("list_workspace", noArgs{}, &s)
		_, err := os.Stat(remove.Path)
		return os.IsNotExist(err) && s.Active == homeID && !slices.ContainsFunc(s.Terminals, func(term Terminal) bool { return term.ID == worktree.ID })
	})

	exitShell(homeID)
	tool("list_workspace", noArgs{}, &s)
	if s.Active != "" || len(s.Checkouts) != 0 {
		t.Fatal(s)
	}

	testSessionRecovery(t, p, repo, tool)
	testManualRecovery(t, p, repo, tool)

	// Check the real directories in tmux, independently of Kowloon's metadata.
	if err := dispatch([]string{"--stop"}); err != nil {
		t.Fatal(err)
	}
	literal := filepath.Join(base, "checkout #{session_name} ## '100%' ;")
	if err := os.Mkdir(literal, 0700); err != nil {
		t.Fatal(err)
	}
	if err := dispatch([]string{"--detach", "--no-restore", literal}); err != nil {
		t.Fatal(err)
	}
	checkDirectory := func(target, format, want string) {
		t.Helper()
		got, err := p.tm("display-message", "-p", "-t", target, format)
		if err != nil || got != want {
			t.Fatalf("%s %s: got %q, want %q: %v", target, format, got, want, err)
		}
	}
	checkDirectory("kowloon:workspace.0", "#{session_path}", literal)
	tool("list_workspace", noArgs{}, &s)
	checkDirectory(s.Active, "#{pane_current_path}", literal)
	if err := dispatch([]string{"--restart"}); err != nil {
		t.Fatal(err)
	}
	checkDirectory("kowloon:workspace.0", "#{pane_current_path}", p.dir)
	var restored Snapshot
	tool("list_workspace", noArgs{}, &restored)
	if !restored.SystemViewer {
		t.Fatal("lost the image viewer preference across restarts")
	}
	if err := dispatch([]string{"--stop"}); err != nil {
		t.Fatal(err)
	}
	if err := dispatch([]string{"--detach"}); err != nil {
		t.Fatal(err)
	}
	tool("list_workspace", noArgs{}, &s)
	checkDirectory(s.Active, "#{pane_current_path}", literal)
}
