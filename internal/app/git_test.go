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
	result, err := w.removeTree(removeTreeArgs{Path: tree.Path, ExpectedHead: c.Head})
	if err != nil || result.Removed || !slices.Equal(result.Blockers, got.Blockers) {
		t.Fatal(result, err)
	}
}

func TestRemovalMergeGuards(t *testing.T) {
	w, tree, run := worktreeFixture(t)
	a := inspectTreeArgs{Path: tree.Path, RequireMergedInto: "main"}
	initial, err := w.inspectTree(a)
	if err != nil || initial.MergeStatus != "ancestor" {
		t.Fatal(initial, err)
	}
	if err := os.WriteFile(filepath.Join(tree.Path, "feature"), []byte("work"), 0600); err != nil {
		t.Fatal(err)
	}
	run(tree.Path, "add", "feature")
	run(tree.Path, "-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", "work")
	next, err := w.inspectTree(a)
	if err != nil || next.MergeStatus != "unmerged" || next.MergedInto != "" || next.SafeToRemove {
		t.Fatal(next, err)
	}
	remove := removeTreeArgs{Path: tree.Path, ExpectedHead: initial.Head}
	blocked := func(want string) {
		t.Helper()
		got, err := w.removeTree(remove)
		if err != nil || got.Removed || !slices.Contains(got.Blockers, want) {
			t.Fatal(got, err)
		}
	}
	blocked("head_changed")
	remove.ExpectedHead = next.Head
	remove.RequireMergedInto = "missing"
	blocked("merge_unverified")
	remove.RequireMergedInto = tree.Branch
	blocked("merge_unverified")
	remove.RequireMergedInto = "main"
	blocked("not_merged")
	run(tree.Repo, "merge", "--ff-only", tree.Branch)
	remove.DeleteMergedBranch = true
	remove.RequireMergedInto = ""
	blocked("branch_deletion_requires_ancestry")
	remove.RequireMergedInto = "main"
	got, err := w.removeTree(remove)
	if err != nil || !got.Removed || !got.BranchDeleted {
		t.Fatal(got, err)
	}
	if _, err := git(tree.Repo, "show-ref", "--verify", "refs/heads/"+tree.Branch); err == nil {
		t.Fatal("branch still present")
	}
	if ref, err := git(tree.Repo, "rev-parse", "HEAD"); err != nil || ref != next.Head {
		t.Fatal(ref, err)
	}
}

func TestSquashMergeInspection(t *testing.T) {
	w, tree, run := worktreeFixture(t)
	commit := func(dir, name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("work"), 0600); err != nil {
			t.Fatal(err)
		}
		run(dir, "add", name)
		run(dir, "-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "-m", name)
	}
	commit(tree.Path, "one")
	commit(tree.Path, "two")
	run(tree.Repo, "merge", "--squash", tree.Branch)
	commit(tree.Repo, "unrelated")
	report, err := w.inspectTree(inspectTreeArgs{Path: tree.Path, RequireMergedInto: "main"})
	if err != nil || !report.SafeToRemove || report.MergeStatus != "content_match" || report.MergedInto != "main" {
		t.Fatal(report, err)
	}
	remove := removeTreeArgs{Path: tree.Path, ExpectedHead: report.Head, RequireMergedInto: "main", DeleteMergedBranch: true}
	got, err := w.removeTree(remove)
	if err != nil || got.Removed || !slices.Contains(got.Blockers, "branch_deletion_requires_ancestry") {
		t.Fatal(got, err)
	}
	remove.DeleteMergedBranch = false
	got, err = w.removeTree(remove)
	if err != nil || !got.Removed || got.BranchDeleted {
		t.Fatal(got, err)
	}
	run(tree.Repo, "show-ref", "--verify", "refs/heads/"+tree.Branch)
}
