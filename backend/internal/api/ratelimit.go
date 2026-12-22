package api

import (
	"crypto/sha256"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Login throttling (§3.5): 10 failed attempts per (client IP, username)
// within 15 minutes block further attempts until the window ends.
const (
	loginMaxFailures = 10
	loginWindow      = 15 * time.Minute
	// loginMaxKeys bounds the memory a flood of distinct usernames can use.
	loginMaxKeys = 10000
	// loginMaxOverflow bounds the per-IP overflow table, which takes the
	// failures of new keys while every key in the table is blocked.
	loginMaxOverflow = 1000
)

// limiterKey identifies a (client IP, username) pair. The username is kept
// as a digest: login attempts name arbitrary usernames of up to the 1 MiB
// body limit, and the table must not keep them (loginMaxKeys bounds the
// number of keys, so their size has to be fixed).
type limiterKey struct {
	ip       string // parsed from RemoteAddr or X-Forwarded-For, so short
	username [sha256.Size]byte
}

func newLimiterKey(ip, username string) limiterKey {
	return limiterKey{ip: ip, username: sha256.Sum256([]byte(username))}
}

type failureWindow struct {
	count int
	start time.Time
	// refusalNoted is set once a refusal of the blocked key was reported,
	// so a flood of attempts during the block is audited once.
	refusalNoted bool
}

// windowTable counts failures per key in fixed windows of loginWindow,
// holding at most max keys; limit failures block a key until its window
// ends.
type windowTable[K comparable] struct {
	max, limit int
	windows    map[K]*failureWindow
}

func newWindowTable[K comparable](max, limit int) windowTable[K] {
	return windowTable[K]{max: max, limit: limit, windows: map[K]*failureWindow{}}
}

// current is key's window, nil when it has none or it ended.
func (t *windowTable[K]) current(key K, now time.Time) *failureWindow {
	f, ok := t.windows[key]
	if !ok || now.Sub(f.start) >= loginWindow {
		return nil
	}
	return f
}

// blocking is key's window when it blocks key, else nil.
func (t *windowTable[K]) blocking(key K, now time.Time) *failureWindow {
	if f := t.current(key, now); f != nil && f.count >= t.limit {
		return f
	}
	return nil
}

// fail records a failure of key. It reports false, recording nothing, when
// the table is full and every key in it is blocked.
func (t *windowTable[K]) fail(key K, now time.Time) bool {
	if f := t.current(key, now); f != nil {
		f.count++
		return true
	}
	if _, ok := t.windows[key]; !ok && len(t.windows) >= t.max {
		t.evict(now)
		if len(t.windows) >= t.max {
			return false
		}
	}
	t.windows[key] = &failureWindow{count: 1, start: now}
	return true
}

// evict makes room: it drops ended windows and, when none ended, the
// oldest window that does not block its key. A blocked key is never
// dropped before its window ends, so a flood of new keys cannot lift a
// block.
func (t *windowTable[K]) evict(now time.Time) {
	var oldest K
	var oldestStart time.Time
	found := false
	for key, f := range t.windows {
		if now.Sub(f.start) >= loginWindow {
			delete(t.windows, key)
			continue
		}
		if f.count < t.limit && (!found || f.start.Before(oldestStart)) {
			oldest, oldestStart, found = key, f.start, true
		}
	}
	if len(t.windows) >= t.max && found {
		delete(t.windows, oldest)
	}
}

type loginLimiter struct {
	mu  sync.Mutex
	now func() time.Time
	// keys counts failures per (client IP, username).
	keys windowTable[limiterKey]
	// overflow counts, per client IP, the failures of keys that found
	// keys full of blocked entries: new usernames are still throttled
	// then, by their client IP.
	overflow windowTable[string]
}

func newLoginLimiter(now func() time.Time) *loginLimiter {
	return &loginLimiter{
		now:      now,
		keys:     newWindowTable[limiterKey](loginMaxKeys, loginMaxFailures),
		overflow: newWindowTable[string](loginMaxOverflow, loginMaxFailures),
	}
}

// blockingWindow is the window that blocks key, the one ending last when
// several do; nil when key may try.
func (l *loginLimiter) blockingWindow(key limiterKey, now time.Time) *failureWindow {
	var out *failureWindow
	for _, f := range []*failureWindow{l.keys.blocking(key, now), l.overflow.blocking(key.ip, now)} {
		if f != nil && (out == nil || f.start.After(out.start)) {
			out = f
		}
	}
	return out
}

// blocked returns how long key must still wait, or 0.
func (l *loginLimiter) blocked(key limiterKey) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f := l.blockingWindow(key, now)
	if f == nil {
		return 0
	}
	return max(0, f.start.Add(loginWindow).Sub(now))
}

// firstRefusal reports whether this is the first refused attempt during
// the block that refuses key: only that one is audited and logged.
func (l *loginLimiter) firstRefusal(key limiterKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.blockingWindow(key, l.now())
	if f == nil || f.refusalNoted {
		return false
	}
	f.refusalNoted = true
	return true
}

// fail records a failed attempt. When the key table is full of blocked
// keys, the failure counts against the client IP in the overflow table;
// when that is full of blocked IPs too, the failure is not recorded.
func (l *loginLimiter) fail(key limiterKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !l.keys.fail(key, now) {
		l.overflow.fail(key.ip, now)
	}
}

// reset forgets key's failures after a successful attempt. The client
// IP's overflow count stays: it holds other usernames' failures.
func (l *loginLimiter) reset(key limiterKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.keys.windows, key)
}

// clientIP is the caller's address. Behind a trusted proxy it is the last
// X-Forwarded-For entry: the address that proxy saw, which a client cannot
// forge by sending its own header.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			entries := strings.Split(values[len(values)-1], ",")
			if ip := strings.TrimSpace(entries[len(entries)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
