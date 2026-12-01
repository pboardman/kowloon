package app

import (
	"cmp"
	"math"
	"slices"
)

// Unranked agents follow the saved order in terminal creation order.
func (s Snapshot) terminalsInAgentOrder() []Terminal {
	agents := slices.Clone(s.Terminals)
	slices.SortStableFunc(agents, func(a, b Terminal) int {
		return cmp.Compare(cmp.Or(a.agentRank, math.MaxInt), cmp.Or(b.agentRank, math.MaxInt))
	})
	return agents
}

func (w *workspace) moveAgent(id string, step int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	terminals := w.snapshotLocked().terminalsInAgentOrder()
	agents := slices.DeleteFunc(terminals, func(t Terminal) bool { return !t.hasAgent() })
	i := slices.IndexFunc(agents, func(t Terminal) bool { return t.ID == id })
	j := i + step
	if i < 0 || j < 0 || j >= len(agents) {
		return nil
	}
	// Reserve the positions of hidden agents and temporarily unavailable panes.
	last := 0
	for _, t := range w.terms {
		last = max(last, t.term.agentRank)
	}
	for _, p := range w.pending {
		last = max(last, p.AgentRank)
	}
	for _, t := range agents {
		if t.agentRank == 0 {
			last++
			w.terms[t.ID].term.agentRank = last
		}
	}
	a, b := w.terms[id], w.terms[agents[j].ID]
	a.term.agentRank, b.term.agentRank = b.term.agentRank, a.term.agentRank
	if err := w.saveLocked(); err != nil {
		for _, t := range agents {
			w.terms[t.ID].term.agentRank = t.agentRank
		}
		return err
	}
	return nil
}
