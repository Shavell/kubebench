package api

import (
	"os"
	"testing"

	"k8s.io/client-go/kubernetes/fake"

	"kubebench/internal/store"
)

// TestMain hashes test passwords at bcrypt's minimum cost (see
// store.UseFastPasswordHashingForTests) and builds a fake clientset once,
// so that the first test does not pay for client-go's lazy set-up of the
// fakes (tens of milliseconds) when tests run shuffled.
func TestMain(m *testing.M) {
	store.UseFastPasswordHashingForTests()
	fake.NewClientset()
	os.Exit(m.Run())
}
