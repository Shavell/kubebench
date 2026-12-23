package plugin

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func jsonRequest(contentType, body string) (*httptest.ResponseRecorder, *http.Request) {
	r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	return httptest.NewRecorder(), r
}

// reasonOf is the status and reason code of a *RequestError ("" for nil).
func reasonOf(t *testing.T, err error) (int, string) {
	t.Helper()
	if err == nil {
		return 0, ""
	}
	var re *RequestError
	if !errors.As(err, &re) {
		t.Fatalf("error %v is not a *RequestError", err)
	}
	code, _ := re.Reason()
	return re.Status, code.String()
}

func TestDecodeJSON(t *testing.T) {
	type target struct {
		Name string `json:"name"`
	}
	for _, tc := range []struct {
		contentType, body string
		optional          bool
		status            int
		reason            string
	}{
		{"application/json", `{"name":"a"}`, false, 0, ""},
		{"application/json; charset=utf-8", `{"name":"a"}`, false, 0, ""},
		{"Application/JSON", " {\"name\":\"a\"}\n", false, 0, ""},
		{"", ``, true, 0, ""},
		{"text/plain", ``, true, 0, ""},
		{"", ``, false, http.StatusBadRequest, "request.body_required"},
		{"application/json", `null`, false, http.StatusBadRequest, "request.body_required"},
		{"application/json", " ", true, http.StatusBadRequest, "request.body_required"},
		{"", `{"name":"a"}`, true, http.StatusUnsupportedMediaType, "request.json_required"},
		{"application/merge-patch+json", `{}`, false, http.StatusUnsupportedMediaType, "request.json_required"},
		{"application/json", `{"nam":"a"}`, false, http.StatusBadRequest, "request.invalid_json"},
		{"application/json", `[1]`, false, http.StatusBadRequest, "request.invalid_json"},
		{"application/json", `{} x`, false, http.StatusBadRequest, "request.trailing_data"},
		{"application/json", `{}{}`, false, http.StatusBadRequest, "request.trailing_data"},
		{"application/json", `{"name":"` + strings.Repeat("a", 64) + `"}`, false, http.StatusRequestEntityTooLarge, "request.too_large"},
	} {
		w, r := jsonRequest(tc.contentType, tc.body)
		var v target
		decode := DecodeJSON
		if tc.optional {
			decode = DecodeOptionalJSON
		}
		status, reason := reasonOf(t, decode(w, r, &v, 64))
		if status != tc.status || reason != tc.reason {
			t.Errorf("%q %q (optional %v): %d %q, want %d %q", tc.contentType, tc.body, tc.optional, status, reason, tc.status, tc.reason)
		}
		if tc.status == 0 && tc.body != "" && v.Name != "a" {
			t.Errorf("%q: decoded %+v", tc.body, v)
		}
	}
}

func TestWriteRequestError(t *testing.T) {
	w, r := jsonRequest("text/plain", `{}`)
	err := DecodeJSON(w, r, &struct{}{}, 1<<10)
	rec := httptest.NewRecorder()
	if !WriteRequestError(rec, err) {
		t.Fatal("not written")
	}
	if rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), `"code":"bad_request","reason":"request.json_required"`) {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	if WriteRequestError(httptest.NewRecorder(), errors.New("other")) {
		t.Fatal("wrote another error")
	}
}

func TestSizeText(t *testing.T) {
	for n, want := range map[int64]string{8 << 20: "8 MiB", 16 << 10: "16 KiB", 1536 << 10: "1536 KiB", 100: "100 bytes"} {
		if got := SizeText(n); got != want {
			t.Errorf("SizeText(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestQueryBool(t *testing.T) {
	for _, tc := range []struct {
		query    string
		fallback bool
		value    bool
		valid    bool
	}{
		{"", true, true, true},
		{"x=true", false, true, true},
		{"x=false", true, false, true},
		{"x=", false, false, false},
		{"x=1", false, false, false},
		{"x=TRUE", false, false, false},
		{"x=true&x=true", false, false, false},
	} {
		q, _ := url.ParseQuery(tc.query)
		value, err := QueryBool(q, "x", tc.fallback)
		if value != tc.value || (err == nil) != tc.valid {
			t.Errorf("%q: %v, %v", tc.query, value, err)
		}
		if err != nil {
			if _, reason := reasonOf(t, err); reason != "field.boolean" {
				t.Errorf("%q: reason %q", tc.query, reason)
			}
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/x?x=true&y=%zz", nil)
	if _, err := RequestBool(r, "x", false); err == nil {
		t.Fatal("RequestBool accepted a malformed query")
	} else if _, reason := reasonOf(t, err); reason != "request.invalid_query" {
		t.Fatalf("reason %q", reason)
	}
}
