package ratelimit

import "time"

// SetClock replaces the Limiter's clock, so tests can move time without
// sleeping. Only for tests in this package's _test files.
func (l *Limiter) SetClock(now func() time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
	l.lastSweep = now()
}

// Keys is how many buckets the Limiter holds.
func (l *Limiter) Keys() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
