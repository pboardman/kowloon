package app

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestMoveRepoRows(t *testing.T) {
	w := newWorkspace(runtimePaths{config: t.TempDir()}, "%0")
	w.instance, w.active = "test", "%1"
	alpha := Checkout{Repo: "/alpha", Path: "/alpha"}
	beta := Checkout{Repo: "/beta", Path: "/beta"}
	one := Checkout{Repo: "/alpha", Path: "/trees/one"}
	two := Checkout{Repo: "/alpha", Path: "/trees/two"}
	for i, c := range []Checkout{alpha, one, two, two, beta} {
		id := "%" + strconv.Itoa(i+1)
		w.terms[id] = &tracked{term: Terminal{ID: id, Checkout: c, CWD: c.Path, Status: Status{State: "working"}}}
	}
	w.terms["%4"].term.State = "shell"
	u := newUI(w)
	move := func(key string, direction tea.KeyType, want string) {
		t.Helper()
		u.cursor = slices.IndexFunc(u.rows, func(r row) bool { return r.key == key })
		if u.cursor < 0 {
			t.Fatalf("missing row %q", key)
		}
		u.key(tea.KeyMsg{Type: direction})
		u.rebuild()
		var keys []string
		for _, r := range u.rows {
			keys = append(keys, r.key)
		}
		if got := strings.Join(keys, " "); got != want || u.selected().key != key || w.active != "%1" || u.notice != "" {
			t.Fatalf("move %s: got %q, selection %q, active %q, notice %q", key, got, u.selected().key, w.active, u.notice)
		}
	}
	const reposMoved = "repo:/beta %5 repo:/alpha %1 tree:/trees/one %2 tree:/trees/two %3 %4"
	const treesMoved = "repo:/beta %5 repo:/alpha %1 tree:/trees/two %3 %4 tree:/trees/one %2"
	const termsMoved = "repo:/beta %5 repo:/alpha %1 tree:/trees/two %4 %3 tree:/trees/one %2"
	move("repo:/alpha", tea.KeyShiftDown, reposMoved)
	move("repo:/beta", tea.KeyShiftUp, reposMoved)
	move("tree:/trees/two", tea.KeyShiftUp, treesMoved)
	move("tree:/trees/two", tea.KeyShiftUp, treesMoved)
	move("%4", tea.KeyShiftUp, termsMoved)
	move("%3", tea.KeyShiftDown, termsMoved)
	saved, err := w.p.readSession()
	if err != nil || saved.Panes[3].RepoRank >= saved.Panes[2].RepoRank || saved.Panes[3].RepoRank == 0 {
		t.Fatal(saved, err)
	}
	if len(saved.RepoGroupRanks) != 4 || saved.RepoGroupRanks["repo:/beta"] >= saved.RepoGroupRanks["repo:/alpha"] ||
		saved.RepoGroupRanks["tree:/trees/two"] >= saved.RepoGroupRanks["tree:/trees/one"] {
		t.Fatal(saved.RepoGroupRanks)
	}
	u.key(tea.KeyMsg{Type: tea.KeyF12})
	if len(u.rows) != 4 || u.rows[0].id != "%1" || u.rows[1].id != "%2" || u.rows[2].id != "%3" || u.rows[3].id != "%5" {
		t.Fatal("unexpected agent order", u.rows)
	}
	u.key(tea.KeyMsg{Type: tea.KeyF12})
	before := maps.Clone(w.repoRanks)
	w.p.config = t.TempDir() + "/missing"
	if err := w.moveRepoRow(u.rows[0], 1); err == nil || !maps.Equal(before, w.repoRanks) {
		t.Fatal("failed save changed the order", err, w.repoRanks)
	}
}
