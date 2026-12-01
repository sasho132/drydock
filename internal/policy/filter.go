package policy

import "strings"

// minIDPrefix is the length of the short container IDs Docker prints.
const minIDPrefix = 12

// Filter keeps the policies selected by only and reports the selectors that
// matched nothing. An empty only selects everything.
//
// A selector is an exact container name, a full ID, or an ID prefix of at
// least 12 characters. Name prefixes never match: selecting "app" must not
// also update, or approve, "app-db".
func Filter(policies []Policy, only []string) (kept []Policy, unmatched []string) {
	if len(only) == 0 {
		return policies, nil
	}
	selected := make([]bool, len(policies))
	for _, want := range only {
		want = strings.TrimSpace(want)
		if want == "" {
			continue
		}
		found := false
		for i, p := range policies {
			if p.Container.Name() == want {
				selected[i], found = true, true
			}
		}
		if !found {
			for i, p := range policies {
				id := p.Container.ID()
				if id == want || (len(want) >= minIDPrefix && strings.HasPrefix(id, want)) {
					selected[i], found = true, true
				}
			}
		}
		if !found {
			unmatched = append(unmatched, want)
		}
	}
	for i, p := range policies {
		if selected[i] {
			kept = append(kept, p)
		}
	}
	return kept, unmatched
}
