package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func worktreeFixture(t *testing.T) (*workspace, Checkout, func(string, ...string)) {
	t.Helper()
	base, repo := t.TempDir(), t.TempDir()
	run := func(dir string, args ...string) {
		t.Helper()
		if _, err := git(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(repo, "init", "-b", "main")
	run(repo, "-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "--allow-empty", "-m", "initial")
	tree, err := createTree(base, repo, "topic/test")
	if err != nil {
		t.Fatal(err)
	}
	return newWorkspace(runtimePaths{data: base, config: base}, "%0"), tree, run
}

func TestTreeForRemoval(t *testing.T) {
	w, tree, run := worktreeFixture(t)
	repo, base := tree.Repo, w.p.data
	checkBlocked := func(path, reason string) {
		t.Helper()
		if _, err := w.inspectTree(inspectTreeArgs{Path: path}); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %q for %q, got %v", reason, path, err)
		}
	}
	foreign := filepath.Join(base, "elsewhere")
	run(repo, "worktree", "add", "-b", "outside", foreign)
	checkBlocked(foreign, "Kowloon worktree")
	checkBlocked(repo, "Kowloon worktree")
	checkBlocked("topic/test", "absolute")
	sub := filepath.Join(tree.Path, "subdir")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	checkBlocked(sub, "root")
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(tree.Path, alias); err != nil {
		t.Fatal(err)
	}
	checkBlocked(alias, "root")
	run(tree.Path, "switch", "--detach")
	checkBlocked(tree.Path, "branch")
	run(tree.Path, "switch", tree.Branch)
	a := inspectTreeArgs{Path: tree.Path}
	c, err := w.inspectTree(a)
	if err != nil || !c.SafeToRemove || c.Branch != tree.Branch || c.MergedInto != "main" {
		t.Fatal(c, err)
	}
	checkFiles := func(blocker string) {
		t.Helper()
		got, err := w.inspectTree(a)
		if err != nil || got.SafeToRemove || !slices.Contains(got.Blockers, blocker) {
			t.Fatal(got, err)
		}
	}

	file := filepath.Join(sub, ".env")
	if err := os.WriteFile(file, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	run(repo, "config", "status.showUntrackedFiles", "no")
	checkFiles("untracked_files")
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte(".env\n"), 0600); err != nil {
		t.Fatal(err)
	}
	checkFiles("ignored_files")
	run(tree.Path, "add", "-f", file)
	checkFiles("modified_files")
	for _, name := range []string{"subdir/line\nname", "subdir/second", "subdir/ignored/.env"} {
		path := filepath.Join(tree.Path, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("local"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := w.inspectTree(a)
	if err != nil || got.ModifiedFiles != 1 || got.UntrackedFiles != 2 || got.IgnoredFiles != 1 || len(got.Blockers) != 3 {
		t.Fatal(got, err)
	}
}
