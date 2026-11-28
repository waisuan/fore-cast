package handlers

import (
	"strings"
	"sync"
	"time"
)

const (
	maxLoginFailures = 5
	loginLockout     = 15 * time.Minute
)

// loginLimiter allows maxLoginFailures password attempts per username, then
// locks it for loginLockout. Stored passwords are real club passwords, so login
// must not be a free guessing oracle. Only registered users are tracked, so the
// map stays as small as the user list.
// shortcut: per-process memory, fine with one web instance; move to Postgres if the web service scales out.
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*loginAttempts
}

type loginAttempts struct {
	count       int
	last        time.Time
	lockedUntil time.Time
}

// allow reserves one password attempt atomically, so parallel requests cannot
// all pass a check before any failure is recorded. A good password calls reset.
func (l *loginLimiter) allow(user string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.attempts == nil {
		l.attempts = map[string]*loginAttempts{}
	}
	k := strings.ToLower(user)
	a := l.attempts[k]
	if a == nil {
		a = &loginAttempts{}
		l.attempts[k] = a
	}
	if now.Before(a.lockedUntil) {
		return false
	}
	if now.Sub(a.last) > loginLockout {
		a.count = 0 // old typos expire
	}
	a.last = now
	a.count++
	if a.count >= maxLoginFailures {
		a.count = 0
		a.lockedUntil = now.Add(loginLockout)
	}
	return true
}

func (l *loginLimiter) reset(user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, strings.ToLower(user))
}
