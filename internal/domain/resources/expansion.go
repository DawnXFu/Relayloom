package resources

const MaxExpansionEdges = 100_000
const ExpansionLimit = "EXPANSION_LIMIT"

type ExpansionBudget struct {
	used int
}

// Take charges work before expanding an edge, including repeated references.
func (b *ExpansionBudget) Take(edges int) bool {
	if edges > MaxExpansionEdges-b.used {
		return false
	}
	b.used += edges
	return true
}
