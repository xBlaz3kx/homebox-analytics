package products

import (
	"cmp"
	"slices"
)

// linkRecord is a stored record as seen by the linker. Lower numbers are older.
type linkRecord struct {
	ID         int64
	ProductID  string
	ProductSeq int64
	Keys       []string
}

// group is a set of records that form one product. ProductID is empty when it needs a new one.
type group struct {
	ProductID string
	Records   []int64
}

// link groups records that share a key, directly or through other records. Each group keeps the
// oldest product ID among its records, so IDs stay stable when products are joined or split.
func link(records []linkRecord) []group {
	records = slices.Clone(records)
	slices.SortFunc(records, func(a, b linkRecord) int { return cmp.Compare(a.ID, b.ID) })

	byKey := map[string][]int{}
	for i, r := range records {
		for _, k := range r.Keys {
			byKey[k] = append(byKey[k], i)
		}
	}

	var groups []group
	visited := make([]bool, len(records))
	claimed := map[string]bool{}
	for start := range records {
		if visited[start] {
			continue
		}
		visited[start] = true
		members := []int{start}
		for n := 0; n < len(members); n++ {
			for _, k := range records[members[n]].Keys {
				for _, i := range byKey[k] {
					if !visited[i] {
						visited[i] = true
						members = append(members, i)
					}
				}
			}
		}

		var g group
		var seq int64
		for _, i := range members {
			r := records[i]
			g.Records = append(g.Records, r.ID)
			if !claimed[r.ProductID] && (g.ProductID == "" || r.ProductSeq < seq) {
				g.ProductID, seq = r.ProductID, r.ProductSeq
			}
		}
		claimed[g.ProductID] = true
		groups = append(groups, g)
	}
	return groups
}
