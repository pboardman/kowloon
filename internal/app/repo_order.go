package app

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
)

// Leave the base snapshot in creation order for Agent Mode and other callers.
func (s Snapshot) inRepoOrder() Snapshot {
	if len(s.repoRanks) == 0 {
		return s
	}
	rank := func(key string) int { return cmp.Or(s.repoRanks[key], math.MaxInt) }
	s.Checkouts = slices.Clone(s.Checkouts)
	slices.SortStableFunc(s.Checkouts, func(a, b Checkout) int {
		if a.Repo != b.Repo {
			return cmp.Or(cmp.Compare(rank("repo:"+a.Repo), rank("repo:"+b.Repo)), strings.Compare(a.Repo, b.Repo))
		}
		if a.Path == b.Path {
			return 0
		}
		// The main checkout shares the repository header.
		if a.Path == a.Repo {
			return -1
		}
		if b.Path == b.Repo {
			return 1
		}
		return cmp.Compare(rank("tree:"+a.Path), rank("tree:"+b.Path))
	})
	s.Terminals = slices.Clone(s.Terminals)
	slices.SortStableFunc(s.Terminals, func(a, b Terminal) int {
		return cmp.Compare(rank(a.ID), rank(b.ID))
	})
	return s
}

// During startup, tmux can assign a restored terminal a new pane ID.
func (w *workspace) restoreRepoRank(id string, rank int) {
	if rank > 0 {
		if w.repoRanks == nil {
			w.repoRanks = make(map[string]int)
		}
		w.repoRanks[id] = rank
	}
}

func (w *workspace) moveRepoRow(selected row, step int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	rows := repositoryRows(w.snapshotLocked())
	siblings := slices.DeleteFunc(rows, func(r row) bool { return r.orderGroup != selected.orderGroup })
	i := slices.IndexFunc(siblings, func(r row) bool { return r.key == selected.key })
	j := i + step
	if i < 0 || j < 0 || j >= len(siblings) {
		return nil
	}

	// Assign new ranks after any hidden rows, including panes waiting for restore.
	ranks := make(map[string]int, len(w.repoRanks))
	maps.Copy(ranks, w.repoRanks)
	last := 0
	for _, rank := range ranks {
		last = max(last, rank)
	}
	for _, pane := range w.pending {
		last = max(last, pane.RepoRank)
	}
	for _, r := range siblings {
		if ranks[r.key] == 0 {
			last++
			ranks[r.key] = last
		}
	}
	a, b := selected.key, siblings[j].key
	ranks[a], ranks[b] = ranks[b], ranks[a]
	previous := w.repoRanks
	w.repoRanks = ranks
	if err := w.saveLocked(); err != nil {
		w.repoRanks = previous
		return err
	}
	return nil
}
