package resources

// UpstreamIdentity contains the evidence that may identify an upstream
// declaration in a subsequent snapshot of the same source.
type UpstreamIdentity struct {
	Key         string
	Fingerprint string
}

// MatchUpstream returns one old index per new item, or -1 for an unmatched
// item. Unique upstream keys take priority over fingerprints. Fingerprints
// can only match a unique pair among the remaining items.
func MatchUpstream(old, next []UpstreamIdentity) []int {
	matches := make([]int, len(next))
	for i := range matches {
		matches[i] = -1
	}
	used := make([]bool, len(old))
	match := func(value func(UpstreamIdentity) string) {
		oldIndex := make(map[string]int, len(old))
		for i, item := range old {
			if used[i] {
				continue
			}
			key := value(item)
			if key == "" {
				continue
			}
			if _, exists := oldIndex[key]; exists {
				oldIndex[key] = -1
				continue
			}
			oldIndex[key] = i
		}
		nextCount := make(map[string]int, len(next))
		for i, item := range next {
			if matches[i] == -1 {
				nextCount[value(item)]++
			}
		}
		for i, item := range next {
			key := value(item)
			oldItem, exists := oldIndex[key]
			if matches[i] == -1 && exists && oldItem >= 0 && nextCount[key] == 1 {
				matches[i], used[oldItem] = oldItem, true
			}
		}
	}
	match(func(item UpstreamIdentity) string { return item.Key })
	match(func(item UpstreamIdentity) string { return item.Fingerprint })
	return matches
}
