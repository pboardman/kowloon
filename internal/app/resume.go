package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Explicit saves (including --stop) must wait for discovery. A periodic
// refresh alone can miss a conversation opened just before shutdown.
func (w *workspace) saveSession() error {
	if err := w.refresh(); err != nil {
		return err
	}
	w.pollClaudeSessions(context.Background())
	return w.discoverThreads()
}

type paneProbe struct {
	pane                    *tracked
	tty, title, cwd, thread string
}

func (w *workspace) discoverThreads() error {
	w.probeMu.Lock()
	defer w.probeMu.Unlock()
	w.mu.Lock()
	var probes []paneProbe
	var ttys []string
	for _, t := range w.terms {
		if !t.term.hasAgent() || t.term.Program != "codex" {
			continue
		}
		p := paneProbe{t, t.tty, t.term.Title, t.term.CWD, t.thread}
		if t.agent != nil {
			p.cwd, p.thread = t.agent.cwd, t.agent.thread
		} else if t.tty != "" {
			ttys = append(ttys, t.tty)
		}
		probes = append(probes, p)
	}
	w.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	pids := foregroundCodex(ctx, ttys)
	shared := sync.OnceValue(func() []codexThread {
		socket := filepath.Join(codexHome(), "app-server-control", "app-server-control.sock")
		return openThreads(ctx, socket)
	})

	// Probe independent app servers concurrently, outside the workspace lock.
	var group sync.WaitGroup
	ids := make([]string, len(probes))
	for i, p := range probes {
		group.Go(func() {
			if p.pane.agent != nil {
				roots := openThreads(ctx, filepath.Join(p.pane.agent.dir, "rpc"))
				ids[i] = matchCodex(roots, p.cwd, p.title, true)
			} else {
				ids[i] = codexRollout(ctx, pids[p.tty])
				if ids[i] == "" {
					ids[i] = matchCodex(shared(), p.cwd, p.title, false)
				}
			}
		})
	}
	group.Wait()

	w.mu.Lock()
	defer w.mu.Unlock()
	for i, p := range probes {
		id, t := ids[i], p.pane
		if id == "" || id == p.thread || w.terms[t.term.ID] != t || t.term.Program != "codex" || !t.term.hasAgent() {
			continue
		}
		// A hook or an RPC may have supplied a newer ID during discovery.
		if t.agent != nil && t.agent.thread == p.thread {
			t.agent.thread = id
		} else if t.agent == nil && t.thread == p.thread {
			t.thread = id
		}
	}
	return w.saveLocked()
}

func codexHome() string {
	if path := os.Getenv("CODEX_HOME"); path != "" {
		return path
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

func openThreads(ctx context.Context, socket string) []codexThread {
	c, err := dialCodexSocket(ctx, socket)
	if err != nil {
		return nil
	}
	defer c.conn.Close()
	roots, _ := c.loadedRoots(ctx)
	return roots
}

// Only a private app server belongs to a single pane. On a shared server
// even a single thread in the directory might belong to another terminal.
func matchCodex(roots []codexThread, cwd, title string, private bool) string {
	if spinner, rest, ok := strings.Cut(title, " "); ok && spinner != "" && strings.Contains("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏", spinner) {
		title = rest
	}
	if !private && title == filepath.Base(cwd) {
		return "" // An unnamed conversation can still have a known resume ID.
	}
	title = strings.TrimSuffix(title, " | "+filepath.Base(cwd))
	prefix, clipped := strings.CutSuffix(title, "...")
	var match, only string
	for _, t := range roots {
		if t.Cwd != cwd || !threadUUID.MatchString(t.ID) {
			continue
		}
		if only == "" {
			only = t.ID
		} else {
			only = resumePicker
		}
		if title == "" {
			continue
		}
		name := t.Name
		if name == "" {
			name = t.Preview
		}
		if name != title && !(clipped && prefix != "" && strings.HasPrefix(name, prefix)) {
			continue
		}
		if match != "" {
			return resumePicker
		}
		match = t.ID
	}
	if private && match == "" {
		return only
	}
	return match
}

// Restrict process discovery to the foreground group of each pane. Avoid
// command arguments, which can contain prompts and credentials.
func foregroundCodex(ctx context.Context, ttys []string) map[string]string {
	pids := map[string]string{}
	if len(ttys) == 0 {
		return pids
	}
	out, _ := exec.CommandContext(ctx, "ps", "-t", strings.Join(ttys, ","), "-o", "pid=,pgid=,tpgid=,tty=,comm=").Output()
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[1] != f[2] {
			continue
		}
		if _, err := strconv.Atoi(f[0]); err != nil {
			continue
		}
		name := filepath.Base(f[4])
		if name == "codex" {
			pids["/dev/"+strings.TrimPrefix(f[3], "/dev/")] = f[0]
		}
	}
	return pids
}

// Standalone Codex keeps the active rollout file open. Inspect filenames
// only. A daemon's descriptors would mix conversations from many panes.
func codexRollout(ctx context.Context, pid string) string {
	if pid == "" {
		return ""
	}
	var paths []string
	if runtime.GOOS == "darwin" {
		out, _ := exec.CommandContext(ctx, "lsof", "-nP", "-p", pid, "-Fn").Output()
		paths = strings.Split(string(out), "\n")
	} else {
		dir := filepath.Join("/proc", pid, "fd")
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			path, _ := os.Readlink(filepath.Join(dir, f.Name()))
			paths = append(paths, path)
		}
	}
	var match string
	for _, path := range paths {
		name, ok := strings.CutSuffix(filepath.Base(path), ".jsonl")
		if !ok || !strings.HasPrefix(name, "rollout-") || len(name) < 36 {
			continue
		}
		id := name[len(name)-36:]
		if threadUUID.MatchString(id) {
			if match != "" && match != id {
				return resumePicker
			}
			match = id
		}
	}
	return match
}
