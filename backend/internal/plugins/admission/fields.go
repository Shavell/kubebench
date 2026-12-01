package admission

import (
	"time"

	"kubebench/internal/kube"
)

// Defensive readers for unstructured admission policy objects. Any field may be
// missing or, in an object written by hand, have an unexpected type; the
// readers then return the zero value instead of failing the whole list.

// field returns the value at path, or nil.
func field(m map[string]any, path ...string) any {
	var v any = m
	for _, key := range path {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = obj[key]
	}
	return v
}

func str(m map[string]any, path ...string) string {
	s, _ := field(m, path...).(string)
	return s
}

func object(m map[string]any, path ...string) map[string]any {
	obj, _ := field(m, path...).(map[string]any)
	return obj
}

// objects returns the maps of the list at path, skipping other items.
func objects(m map[string]any, path ...string) []map[string]any {
	items, _ := field(m, path...).([]any)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if obj, ok := item.(map[string]any); ok {
			out = append(out, obj)
		}
	}
	return out
}

// stringList returns the strings of the list at path, skipping other items.
func stringList(m map[string]any, path ...string) []string {
	items, _ := field(m, path...).([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// integer reads a JSON number, which decodes as int64 from the API server
// and as float64 from encoding/json.
func integer(m map[string]any, path ...string) (int64, bool) {
	switch n := field(m, path...).(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case float64:
		return int64(n), n == float64(int64(n))
	}
	return 0, false
}

// age formats an object's creationTimestamp like the core lists do.
func age(obj map[string]any) string {
	t, err := time.Parse(time.RFC3339, str(obj, "metadata", "creationTimestamp"))
	if err != nil {
		return kube.FormatAge(time.Time{})
	}
	return kube.FormatAge(t)
}

// Condition is one status condition, as the UI shows it.
type Condition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// conditions reads the conditions list at path.
func conditions(m map[string]any, path ...string) []Condition {
	items := objects(m, path...)
	out := make([]Condition, 0, len(items))
	for _, c := range items {
		out = append(out, Condition{Type: str(c, "type"), Status: str(c, "status"), Reason: str(c, "reason"), Message: str(c, "message")})
	}
	return out
}

// conditionStatus is the status ("True", "False", "Unknown") of the
// condition of type t, or "" when there is none.
func conditionStatus(conds []Condition, t string) string {
	for _, c := range conds {
		if c.Type == t {
			return c.Status
		}
	}
	return ""
}

func boolean(m map[string]any, path ...string) (value, ok bool) {
	value, ok = field(m, path...).(bool)
	return value, ok
}

// unique returns values without duplicates and empty strings, in order.
func unique(values []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range values {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
