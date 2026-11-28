package handlers

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestLoginLimiter_LocksAfterAttemptsThenExpires(t *testing.T) {
	t.Parallel()
	var l loginLimiter
	now := time.Now()
	for i := 0; i < maxLoginFailures-1; i++ {
		assert.True(t, l.allow("M1-0", now))
	}
	assert.True(t, l.allow("m1-0", now), "last attempt, case-insensitive like club usernames")
	assert.False(t, l.allow("M1-0", now), "locked")
	assert.True(t, l.allow("other", now))
	assert.True(t, l.allow("M1-0", now.Add(loginLockout+time.Second)), "lock expires")

	l.reset("other") // a good login clears the count
	for i := 0; i < maxLoginFailures; i++ {
		assert.True(t, l.allow("other", now))
	}

	assert.True(t, l.allow("typo", now))
	assert.True(t, l.allow("typo", now.Add(time.Hour)))
	for i := 0; i < maxLoginFailures-2; i++ {
		assert.True(t, l.allow("typo", now.Add(time.Hour)))
	}
	assert.True(t, l.allow("typo", now.Add(time.Hour)), "attempt from an hour ago expired")
}

// Parallel guesses must not all slip past the limit before any is counted.
func TestLoginLimiter_ParallelAttemptsCapped(t *testing.T) {
	t.Parallel()
	var l loginLimiter
	var allowed atomic.Int32
	var wg sync.WaitGroup
	now := time.Now()
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.allow("alice", now) {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(maxLoginFailures), allowed.Load())
}
