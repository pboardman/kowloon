package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVisitThenLeaveCompletedAgent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	w := newWorkspace(runtimePaths{}, "%0")
	w.active = "%1"
	for _, id := range []string{"%1", "%2", "%3"} {
		w.terms[id] = &tracked{term: Terminal{ID: id}}
	}
	report := func(state string) {
		w.applyEvent(statusEvent{Pane: "%2", Program: "claude", State: state})
	}
	expect := func(icon string) {
		t.Helper()
		got, _ := badge(w.terms["%2"].term)
		if got != icon {
			t.Fatalf("got badge %s, want %s", got, icon)
		}
	}
	selectPane := func(id string) {
		t.Helper()
		if err := w.selectTerm(id); err != nil {
			t.Fatal(err)
		}
	}
	report("idle")
	expect("○")
	report("working")
	report("waiting")
	report("idle")
	expect("✓")
	selectPane("%3")
	expect("✓")
	selectPane("%2")
	report("done")
	expect("✓")
	selectPane("%1")
	report("idle")
	report("done")
	expect("○")
	report("working")
	report("done")
	expect("✓")
}
