package state

// maxRollbackPoints bounds how many entries trimming may protect, so that
// containers which no longer exist cannot fill the history.
const maxRollbackPoints = maxHistory / 2

// trim drops the oldest entries beyond limit, but keeps the entry each
// container would be rolled back to.
func trim(history []Entry, limit, maxProtected int) []Entry {
	excess := len(history) - limit
	if excess <= 0 {
		return history
	}
	protected := map[int]bool{}
	seen := map[string]bool{}
	for i := len(history) - 1; i >= 0 && len(protected) < maxProtected; i-- {
		if e := history[i]; e.rollbackPoint() && !seen[e.Container] {
			seen[e.Container] = true
			protected[i] = true
		}
	}
	kept := make([]Entry, 0, limit)
	for i, e := range history {
		if excess > 0 && !protected[i] {
			excess--
			continue
		}
		kept = append(kept, e)
	}
	return kept
}

func (e Entry) rollbackPoint() bool { return e.Status == StatusUpdated && e.Snapshot != nil }
