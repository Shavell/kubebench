package kube

import (
	"fmt"
	"testing"
	"time"
)

// testAccess is an access cache on a clock the test moves.
type testAccess struct {
	cache *accessCache
	clock time.Time
}

func newTestAccess() *testAccess {
	a := &testAccess{cache: newAccessCache(), clock: cacheStart}
	a.cache.now = func() time.Time { return a.clock }
	return a
}

// checkIn is the list-pods check in namespace ns.
func checkIn(ns string) AccessCheck {
	return AccessCheck{Verb: "list", Resource: "pods", Namespace: ns}
}

// fill stores n allowed checks in namespaces <prefix>0 … <prefix><n-1>.
func (a *testAccess) fill(prefix string, n int) {
	for i := range n {
		a.cache.store(checkIn(fmt.Sprint(prefix, i)), true)
	}
}

type lookup struct{ allowed, ok bool }

func (a *testAccess) lookup(q AccessCheck) lookup {
	allowed, ok := a.cache.lookup(q)
	return lookup{allowed, ok}
}

func TestAccessCacheLookup(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after time.Duration
		want  lookup
	}{
		{"an allowed check just stored", 0, lookup{true, true}},
		{"an allowed check at its expiry", accessTTL, lookup{true, true}},
		{"an allowed check past its expiry", accessTTL + time.Nanosecond, lookup{false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestAccess()
			a.cache.store(checkIn("team-a"), true)
			a.clock = a.clock.Add(tc.after)
			if got := a.lookup(checkIn("team-a")); got != tc.want {
				t.Fatalf("lookup = %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("a denied check", func(t *testing.T) {
		a := newTestAccess()
		a.cache.store(checkIn("team-a"), false)
		if got := a.lookup(checkIn("team-a")); got != (lookup{false, true}) {
			t.Fatalf("lookup = %+v, want a cached denial", got)
		}
	})

	t.Run("a check never stored", func(t *testing.T) {
		a := newTestAccess()
		a.cache.store(checkIn("team-a"), true)
		if got := a.lookup(checkIn("team-b")); got != (lookup{false, false}) {
			t.Fatalf("lookup = %+v, want a miss", got)
		}
	})

	t.Run("a check stored again: the newer answer", func(t *testing.T) {
		a := newTestAccess()
		a.cache.store(checkIn("team-a"), true)
		a.cache.store(checkIn("team-a"), false)
		if got := a.lookup(checkIn("team-a")); got != (lookup{false, true}) {
			t.Fatalf("lookup = %+v, want the denial stored last", got)
		}
	})
}

func TestAccessCacheBound(t *testing.T) {
	t.Run("one entry below the bound: all kept", func(t *testing.T) {
		a := newTestAccess()
		a.fill("ns", maxAccessEntries)
		if n, first := len(a.cache.entries), a.lookup(checkIn("ns0")); n != maxAccessEntries || first != (lookup{true, true}) {
			t.Fatalf("%d entries, ns0 %+v; want %d, ns0 kept", n, first, maxAccessEntries)
		}
	})

	t.Run("at the bound: expired entries go, valid ones stay", func(t *testing.T) {
		a := newTestAccess()
		a.fill("old", maxAccessEntries/2)
		a.clock = a.clock.Add(accessTTL + time.Nanosecond)
		a.fill("new", maxAccessEntries/2)
		a.cache.store(checkIn("last"), true)
		if n, kept := len(a.cache.entries), a.lookup(checkIn("new0")); n != maxAccessEntries/2+1 || kept != (lookup{true, true}) {
			t.Fatalf("%d entries, new0 %+v; want %d, new0 kept", n, kept, maxAccessEntries/2+1)
		}
	})

	t.Run("at the bound with nothing expired: started over", func(t *testing.T) {
		a := newTestAccess()
		a.fill("ns", maxAccessEntries)
		a.cache.store(checkIn("last"), true)
		if n, last := len(a.cache.entries), a.lookup(checkIn("last")); n != 1 || last != (lookup{true, true}) {
			t.Fatalf("%d entries, last %+v; want only the new entry", n, last)
		}
	})
}
