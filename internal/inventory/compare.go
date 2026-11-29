package inventory

import "sort"

// SnapshotDiff is what differs between two snapshots, such as two states over time or staging
// and production. Values are compared after masking, so a changed secret doesn't show here.
type SnapshotDiff struct {
	Added   []string       `json:"added"`
	Removed []string       `json:"removed"`
	Changed []ChangedEntry `json:"changed"`
	Same    int            `json:"unchanged"`
}

// ChangedEntry is a resource present in both with different values.
type ChangedEntry struct {
	Address string   `json:"address"`
	Type    string   `json:"type"`
	Changes []Change `json:"changes"`
}

// Diff compares base with head by address.
func Diff(base, head *Snapshot) SnapshotDiff {
	d := SnapshotDiff{Added: []string{}, Removed: []string{}, Changed: []ChangedEntry{}}
	baseBy := map[string]*Resource{}
	for _, r := range base.Resources {
		baseBy[r.Address] = r
	}
	seen := map[string]bool{}
	for _, h := range head.Resources {
		seen[h.Address] = true
		b, ok := baseBy[h.Address]
		if !ok {
			d.Added = append(d.Added, h.Address)
			continue
		}
		changes, _ := diffValues(b.Values, h.Values, b.Values, h.Values, nil)
		if len(changes) == 0 {
			d.Same++
			continue
		}
		d.Changed = append(d.Changed, ChangedEntry{Address: h.Address, Type: h.Type, Changes: changes})
	}
	for _, b := range base.Resources {
		if !seen[b.Address] {
			d.Removed = append(d.Removed, b.Address)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Removed)
	sort.Slice(d.Changed, func(i, j int) bool { return d.Changed[i].Address < d.Changed[j].Address })
	return d
}
