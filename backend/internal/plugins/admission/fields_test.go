package admission

import (
	"testing"
	"time"
)

func TestField(t *testing.T) {
	t.Run("a nested value", func(t *testing.T) {
		m := map[string]any{"spec": map[string]any{"name": "web"}}
		equal(t, "field", field(m, "spec", "name"), any("web"))
	})
	t.Run("a missing key", func(t *testing.T) {
		m := map[string]any{"spec": map[string]any{}}
		equal(t, "field", field(m, "spec", "name"), nil)
	})
	t.Run("a path through a value that is not an object", func(t *testing.T) {
		m := map[string]any{"spec": "web"}
		equal(t, "field", field(m, "spec", "name"), nil)
	})
	t.Run("an empty path", func(t *testing.T) {
		m := map[string]any{"kind": "ClusterPolicy"}
		equal(t, "field", field(m), any(m))
	})
}

func TestStr(t *testing.T) {
	t.Run("a string", func(t *testing.T) {
		equal(t, "str", str(map[string]any{"name": "web"}, "name"), "web")
	})
	t.Run("a number", func(t *testing.T) {
		equal(t, "str", str(map[string]any{"name": int64(7)}, "name"), "")
	})
	t.Run("a missing field", func(t *testing.T) {
		equal(t, "str", str(map[string]any{}, "name"), "")
	})
}

func TestObject(t *testing.T) {
	t.Run("an object", func(t *testing.T) {
		m := map[string]any{"spec": map[string]any{"a": "b"}}
		equal(t, "object", object(m, "spec"), map[string]any{"a": "b"})
	})
	t.Run("a list", func(t *testing.T) {
		m := map[string]any{"spec": []any{}}
		equal(t, "object", object(m, "spec"), nil)
	})
}

func TestObjects(t *testing.T) {
	t.Run("a list of objects", func(t *testing.T) {
		m := map[string]any{"items": []any{map[string]any{"a": "1"}, map[string]any{"a": "2"}}}
		equal(t, "objects", objects(m, "items"), []map[string]any{{"a": "1"}, {"a": "2"}})
	})
	t.Run("a list with items that are not objects", func(t *testing.T) {
		m := map[string]any{"items": []any{"x", map[string]any{"a": "1"}, int64(3)}}
		equal(t, "objects", objects(m, "items"), []map[string]any{{"a": "1"}})
	})
	t.Run("a value that is not a list", func(t *testing.T) {
		m := map[string]any{"items": map[string]any{"a": "1"}}
		equal(t, "objects", objects(m, "items"), []map[string]any{})
	})
}

func TestStringList(t *testing.T) {
	t.Run("a list of strings", func(t *testing.T) {
		m := map[string]any{"hostnames": []any{"a.example.com", "b.example.com"}}
		equal(t, "stringList", stringList(m, "hostnames"), []string{"a.example.com", "b.example.com"})
	})
	t.Run("a list with items that are not strings", func(t *testing.T) {
		m := map[string]any{"hostnames": []any{"a.example.com", int64(1), nil}}
		equal(t, "stringList", stringList(m, "hostnames"), []string{"a.example.com"})
	})
	t.Run("a missing list", func(t *testing.T) {
		equal(t, "stringList", stringList(map[string]any{}, "hostnames"), []string{})
	})
}

type intResult struct {
	N  int64
	OK bool
}

func readInteger(m map[string]any, path ...string) intResult {
	n, ok := integer(m, path...)
	return intResult{n, ok}
}

func TestInteger(t *testing.T) {
	t.Run("an int64 from the API server", func(t *testing.T) {
		equal(t, "integer", readInteger(map[string]any{"port": int64(443)}, "port"), intResult{443, true})
	})
	t.Run("an int", func(t *testing.T) {
		equal(t, "integer", readInteger(map[string]any{"port": 8080}, "port"), intResult{8080, true})
	})
	t.Run("a whole float64 from encoding/json", func(t *testing.T) {
		equal(t, "integer", readInteger(map[string]any{"port": float64(80)}, "port"), intResult{80, true})
	})
	t.Run("a fractional float64", func(t *testing.T) {
		equal(t, "integer", readInteger(map[string]any{"port": 80.5}, "port"), intResult{80, false})
	})
	t.Run("a negative number", func(t *testing.T) {
		equal(t, "integer", readInteger(map[string]any{"port": int64(-1)}, "port"), intResult{-1, true})
	})
	t.Run("zero", func(t *testing.T) {
		equal(t, "integer", readInteger(map[string]any{"port": int64(0)}, "port"), intResult{0, true})
	})
	t.Run("a string", func(t *testing.T) {
		equal(t, "integer", readInteger(map[string]any{"port": "80"}, "port"), intResult{0, false})
	})
	t.Run("a missing field", func(t *testing.T) {
		equal(t, "integer", readInteger(map[string]any{}, "port"), intResult{0, false})
	})
}

func TestAge(t *testing.T) {
	t.Run("a creationTimestamp three hours ago", func(t *testing.T) {
		created := time.Now().Add(-3*time.Hour - time.Minute).UTC().Format(time.RFC3339)
		obj := map[string]any{"metadata": map[string]any{"creationTimestamp": created}}
		equal(t, "age", age(obj), "3h")
	})
	t.Run("no creationTimestamp", func(t *testing.T) {
		equal(t, "age", age(map[string]any{"metadata": map[string]any{}}), "—")
	})
	t.Run("a creationTimestamp that is not RFC 3339", func(t *testing.T) {
		obj := map[string]any{"metadata": map[string]any{"creationTimestamp": "yesterday"}}
		equal(t, "age", age(obj), "—")
	})
}

func TestConditions(t *testing.T) {
	t.Run("conditions with every field", func(t *testing.T) {
		m := map[string]any{"conditions": []any{
			map[string]any{"type": "Accepted", "status": "False", "reason": "Invalid", "message": "invalid pattern"},
		}}
		equal(t, "conditions", conditions(m, "conditions"), []Condition{{Type: "Accepted", Status: "False", Reason: "Invalid", Message: "invalid pattern"}})
	})
	t.Run("a condition with only a type", func(t *testing.T) {
		m := map[string]any{"conditions": []any{map[string]any{"type": "Programmed"}}}
		equal(t, "conditions", conditions(m, "conditions"), []Condition{{Type: "Programmed"}})
	})
	t.Run("no conditions", func(t *testing.T) {
		equal(t, "conditions", conditions(map[string]any{}, "conditions"), []Condition{})
	})
}

func TestConditionStatus(t *testing.T) {
	t.Run("the condition of the type", func(t *testing.T) {
		conds := []Condition{{Type: "Accepted", Status: "True"}, {Type: "Programmed", Status: "False"}}
		equal(t, "status", conditionStatus(conds, "Programmed"), "False")
	})
	t.Run("two conditions of the type", func(t *testing.T) {
		conds := []Condition{{Type: "Accepted", Status: "Unknown"}, {Type: "Accepted", Status: "True"}}
		equal(t, "status", conditionStatus(conds, "Accepted"), "Unknown")
	})
	t.Run("no condition of the type", func(t *testing.T) {
		conds := []Condition{{Type: "Accepted", Status: "True"}}
		equal(t, "status", conditionStatus(conds, "Programmed"), "")
	})
}

type boolResult struct{ Value, OK bool }

func readBoolean(m map[string]any, path ...string) boolResult {
	v, ok := boolean(m, path...)
	return boolResult{v, ok}
}

func TestBoolean(t *testing.T) {
	t.Run("true", func(t *testing.T) {
		equal(t, "boolean", readBoolean(map[string]any{"created": true}, "created"), boolResult{true, true})
	})
	t.Run("false", func(t *testing.T) {
		equal(t, "boolean", readBoolean(map[string]any{"created": false}, "created"), boolResult{false, true})
	})
	t.Run("a string", func(t *testing.T) {
		equal(t, "boolean", readBoolean(map[string]any{"created": "true"}, "created"), boolResult{false, false})
	})
	t.Run("a missing field", func(t *testing.T) {
		equal(t, "boolean", readBoolean(map[string]any{}, "created"), boolResult{false, false})
	})
}

func TestUnique(t *testing.T) {
	t.Run("duplicates and empty strings", func(t *testing.T) {
		equal(t, "unique", unique([]string{"Deny", "", "Audit", "Deny", ""}), []string{"Deny", "Audit"})
	})
	t.Run("no values", func(t *testing.T) {
		equal(t, "unique", unique(nil), []string{})
	})
}
