package store

import "time"

// SetListThresholds lowers the thresholds of index suggestions for tests
// (ADR 0049): a list as slow as slow counts as slow, a field needs lists
// uses, and a collection rows records.
func SetListThresholds(s *Store, slow time.Duration, lists, rows int) {
	s.listStats.mu.Lock()
	defer s.listStats.mu.Unlock()
	s.listStats.slow, s.listStats.minLists, s.listStats.minRows = slow, lists, rows
}
