package admission

import (
	"os"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

// TestMain pays the fake clientset's one-time set-up (about 50 ms to build
// its type converter) before any test runs, so no test, whichever runs
// first when shuffled, carries it.
func TestMain(m *testing.M) {
	fake.NewClientset()
	os.Exit(m.Run())
}
