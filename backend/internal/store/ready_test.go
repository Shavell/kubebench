package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// holdConnection takes the store's only connection until the test ends,
// as a stuck statement would.
func holdConnection(t *testing.T, s *Store) {
	t.Helper()
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
}

// within fails the test when fn does not return in time, instead of
// letting it hang the suite.
func within(t *testing.T, d time.Duration, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		t.Fatalf("still waiting after %s", d)
		return nil
	}
}

func TestReadyReportsWhetherTheDatabaseAnswers(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.Ready(context.Background()); err != nil {
		t.Fatalf("Ready on an open store: %v", err)
	}
	s.Close()
	if err := s.Ready(context.Background()); err == nil {
		t.Fatal("Ready on a closed store succeeded")
	}
}

func TestReadyEndsWithItsContext(t *testing.T) {
	s, _ := openTemp(t)
	holdConnection(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := within(t, 5*time.Second, func() error { return s.Ready(ctx) }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Ready with the connection held = %v, want the context's deadline", err)
	}
}

func TestUserBySessionEndsWithItsContext(t *testing.T) {
	s, _ := openTemp(t)
	alice := mustUser(t, s, "alice", RoleUser)
	token, err := s.CreateSession(alice.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := s.UserBySession(context.Background(), token); err != nil || u.ID != alice.ID {
		t.Fatalf("UserBySession = %+v, %v", u, err)
	}
	holdConnection(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = within(t, 5*time.Second, func() error { _, err := s.UserBySession(ctx, token); return err })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("UserBySession with the connection held = %v, want the context's deadline", err)
	}
}

func TestInsertAuditGivesUpAfterItsTimeout(t *testing.T) {
	s, _ := openTemp(t)
	defer func(d time.Duration) { auditWriteTimeout = d }(auditWriteTimeout)
	auditWriteTimeout = 50 * time.Millisecond
	holdConnection(t, s)
	err := within(t, 5*time.Second, func() error { return s.InsertAudit(AuditEntry{Username: "alice", Action: "POST /api/x"}) })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("InsertAudit with the connection held = %v, want its timeout", err)
	}
}
