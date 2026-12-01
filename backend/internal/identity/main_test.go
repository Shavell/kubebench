package identity

import (
	"os"
	"testing"

	"kubebench/internal/store"
)

// TestMain hashes test passwords at bcrypt's minimum cost (see
// store.UseFastPasswordHashingForTests).
func TestMain(m *testing.M) {
	store.UseFastPasswordHashingForTests()
	os.Exit(m.Run())
}
