package bot

import (
	"sync"
	"time"
)

type AntiFloodLimiter struct {
	rateLimit time.Duration
	now       func() time.Time

	mu          sync.Mutex
	lastRequest map[int64]time.Time
}

func NewAntiFloodLimiter(rateLimit time.Duration) *AntiFloodLimiter {
	return &AntiFloodLimiter{
		rateLimit:   rateLimit,
		now:         time.Now,
		lastRequest: make(map[int64]time.Time),
	}
}

func (l *AntiFloodLimiter) IsLimited(userID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if prev, ok := l.lastRequest[userID]; ok && now.Sub(prev) < l.rateLimit {
		return true
	}
	l.lastRequest[userID] = now
	return false
}
