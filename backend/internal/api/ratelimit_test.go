package api

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Failed logins may name any username up to the 1 MiB body limit; the
// limiter's table must stay small whatever their length.
func TestLimiterDoesNotKeepUsernames(t *testing.T) {
	l := newLoginLimiter(time.Now, 0)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range 100 {
		l.fail(newLimiterKey("192.0.2.1", strconv.Itoa(i)+strings.Repeat("x", 1<<20)))
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if len(l.keys.windows) != 100 {
		t.Fatalf("entries = %d, want 100", len(l.keys.windows))
	}
	if grown := int64(after.HeapAlloc) - int64(before.HeapAlloc); grown > 8<<20 {
		t.Fatalf("100 failed logins with 1 MiB usernames keep %d MiB", grown>>20)
	}

	// The digest still tells usernames apart.
	long := strings.Repeat("y", 1<<20)
	for range loginMaxFailures {
		l.fail(newLimiterKey("192.0.2.1", long))
	}
	if l.blocked(newLimiterKey("192.0.2.1", long)) == 0 {
		t.Fatal("a long username must be throttled like any other")
	}
	if l.blocked(newLimiterKey("192.0.2.1", long+"z")) != 0 || l.blocked(newLimiterKey("192.0.2.2", long)) != 0 {
		t.Fatal("other usernames and other clients must not be throttled")
	}
}

func newTestLimiter() (*loginLimiter, *fakeClock) {
	clock := &fakeClock{now: time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)}
	return newLoginLimiter(clock.Now, 0), clock
}

func blockKey(l *loginLimiter, key limiterKey) {
	for range loginMaxFailures {
		l.fail(key)
	}
}

// A flood of failed logins with made-up usernames must not push a blocked
// login out of the table, which would lift its block.
func TestLimiterKeepsBlockedKeysUnderAFlood(t *testing.T) {
	l, clock := newTestLimiter()
	admin := newLimiterKey("192.0.2.1", "admin")
	blockKey(l, admin)
	clock.Advance(time.Minute)
	for i := range 2 * loginMaxKeys {
		l.fail(newLimiterKey("192.0.2.1", "junk-"+strconv.Itoa(i)))
		if i%1000 == 0 && l.blocked(admin) == 0 {
			t.Fatalf("the block was lifted after %d junk usernames", i)
		}
	}
	if l.blocked(admin) == 0 {
		t.Fatal("the block was lifted by a flood of junk usernames")
	}
	if n := limiterSize(l); n > loginMaxKeys {
		t.Fatalf("the table holds %d keys, more than %d", n, loginMaxKeys)
	}
	// The block still ends with its window.
	clock.Advance(loginWindow)
	if l.blocked(admin) != 0 {
		t.Fatal("the block outlived its window")
	}
}

// When the table is full, expired windows go first, then the oldest
// unblocked one; blocked ones stay.
func TestLimiterEvictsExpiredThenOldestUnblocked(t *testing.T) {
	l, clock := newTestLimiter()
	old := newLimiterKey("192.0.2.1", "old")
	l.fail(old)
	clock.Advance(time.Minute)
	blocked := newLimiterKey("192.0.2.1", "blocked")
	blockKey(l, blocked)
	oldest := newLimiterKey("192.0.2.1", "oldest-unblocked")
	clock.Advance(time.Minute)
	l.fail(oldest)
	clock.Advance(time.Minute)
	for i := range loginMaxKeys - 3 {
		l.fail(newLimiterKey("192.0.2.2", strconv.Itoa(i)))
	}
	if n := limiterSize(l); n != loginMaxKeys {
		t.Fatalf("size = %d", n)
	}
	// "old" expires, the others do not; the next new key takes its place.
	clock.Advance(loginWindow - 3*time.Minute + 30*time.Second)
	l.fail(newLimiterKey("192.0.2.3", "new-1"))
	if hasKey(l, old) || !hasKey(l, oldest) || !hasKey(l, blocked) {
		t.Fatal("the expired window was not the one evicted")
	}
	// Nothing else expired: the oldest unblocked ones go, never the blocked one.
	l.fail(newLimiterKey("192.0.2.3", "new-2"))
	if hasKey(l, oldest) || !hasKey(l, blocked) || l.blocked(blocked) == 0 || !hasKey(l, newLimiterKey("192.0.2.3", "new-2")) {
		t.Fatal("the oldest unblocked window was not the one evicted")
	}
	if n := limiterSize(l); n > loginMaxKeys || n < loginMaxKeys-loginMaxKeys/100 {
		t.Fatalf("size = %d", n)
	}
}

// A table full of blocked keys counts new keys' failures against their
// client IP in a small overflow table, so they are still throttled.
func TestLimiterOverflowStillThrottles(t *testing.T) {
	l, _ := newTestLimiter()
	for i := range loginMaxKeys {
		blockKey(l, newLimiterKey("198.51.100."+strconv.Itoa(i%250), strconv.Itoa(i)))
	}
	victim := newLimiterKey("192.0.2.1", "admin")
	blockKey(l, victim)
	if l.blocked(victim) == 0 {
		t.Fatal("failures of a new key are not throttled when the table is full")
	}
	if l.blocked(newLimiterKey("192.0.2.9", "admin")) != 0 {
		t.Fatal("the overflow blocked another client")
	}
	if n := limiterSize(l); n > loginMaxKeys+loginMaxOverflow {
		t.Fatalf("size = %d", n)
	}
}

func TestLimiterReset(t *testing.T) {
	l, _ := newTestLimiter()
	key := newLimiterKey("192.0.2.1", "alice")
	for range loginMaxFailures - 1 {
		l.fail(key)
	}
	l.reset(key)
	l.fail(key)
	if l.blocked(key) != 0 {
		t.Fatal("reset did not forget the failures")
	}
}

func limiterSize(l *loginLimiter) int { return len(l.keys.windows) + len(l.overflow.windows) }

func hasKey(l *loginLimiter, key limiterKey) bool { _, ok := l.keys.windows[key]; return ok }

// One client IP may fail at most perIP times in a window, whatever
// usernames it tries; a success does not reset that count.
func TestLimiterCapsFailuresPerIP(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)}
	l := newLoginLimiter(clock.Now, 50)
	for i := range 49 {
		l.fail(newLimiterKey("192.0.2.1", "user-"+strconv.Itoa(i)))
	}
	alice := newLimiterKey("192.0.2.1", "alice")
	if l.blocked(alice) != 0 {
		t.Fatal("blocked before the per-IP limit")
	}
	l.reset(alice) // alice signed in
	l.fail(newLimiterKey("192.0.2.1", "user-49"))
	if l.blocked(alice) == 0 || l.blocked(newLimiterKey("192.0.2.1", "anyone")) == 0 {
		t.Fatal("50 failures of one IP did not block it")
	}
	if !l.firstRefusal(alice) || l.firstRefusal(newLimiterKey("192.0.2.1", "anyone")) {
		t.Fatal("a per-IP block must be reported once")
	}
	if l.blocked(newLimiterKey("192.0.2.2", "alice")) != 0 {
		t.Fatal("the per-IP limit blocked another client")
	}
	clock.Advance(loginWindow)
	if l.blocked(alice) != 0 {
		t.Fatal("the per-IP block outlived its window")
	}

	// A flood of other clients cannot push the blocked IP out.
	for i := range 50 {
		l.fail(newLimiterKey("192.0.2.1", "again-"+strconv.Itoa(i)))
	}
	for i := range 2 * loginMaxKeys {
		l.fail(newLimiterKey("10."+strconv.Itoa(i>>16)+"."+strconv.Itoa(i>>8&255)+"."+strconv.Itoa(i&255), "x"))
	}
	if l.blocked(alice) == 0 {
		t.Fatal("a flood of other clients lifted the per-IP block")
	}
	if len(l.ips.windows) > loginMaxKeys {
		t.Fatalf("the per-IP table holds %d entries", len(l.ips.windows))
	}
}

func TestLimiterPerIPCapCanBeOff(t *testing.T) {
	l, _ := newTestLimiter()
	for i := range 200 {
		l.fail(newLimiterKey("192.0.2.1", "user-"+strconv.Itoa(i)))
	}
	if l.blocked(newLimiterKey("192.0.2.1", "alice")) != 0 {
		t.Fatal("blocked without a per-IP limit")
	}
}
