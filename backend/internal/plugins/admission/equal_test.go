package admission

import (
	"encoding/json"
	"reflect"
	"testing"
)

// equal fails the test when got is not want, showing both as JSON.
func equal[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.MarshalIndent(got, "", "  ")
		w, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("%s:\ngot  %s\nwant %s", what, g, w)
	}
}

// ptr is a pointer to v, for the optional fields of expected values.
func ptr[T any](v T) *T { return &v }
