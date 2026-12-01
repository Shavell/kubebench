package store

import (
	"os"
	"testing"
)

// TestMain hashes test passwords at bcrypt's minimum cost (see
// UseFastPasswordHashingForTests).
func TestMain(m *testing.M) {
	UseFastPasswordHashingForTests()
	os.Exit(m.Run())
}
