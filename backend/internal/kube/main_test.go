package kube

import (
	"os"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

// TestMain builds a fake clientset once, so that the first test does not
// pay for client-go's lazy set-up of the fakes (tens of milliseconds) when
// tests run shuffled.
func TestMain(m *testing.M) {
	fake.NewClientset()
	os.Exit(m.Run())
}
