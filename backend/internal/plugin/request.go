package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"

	"kubebench/internal/reason"
)

// Reading requests. The core API and every plugin read JSON bodies and
// boolean query parameters with these functions, so that one malformed
// request gets one answer wherever it is sent (docs/api.md, Conventions).

// RequestError is a request refused because its body or query string
// cannot be read: status 400, 413 or 415 with code bad_request.
type RequestError struct {
	Status int
	err    *reason.Error
}

func (e *RequestError) Error() string { return e.err.Error() }

// Reason implements reason.Reasoned.
func (e *RequestError) Reason() (reason.Code, reason.Params) { return e.err.Reason() }

func requestError(status int, code reason.Code, params reason.Params) *RequestError {
	return &RequestError{Status: status, err: reason.New(code, params)}
}

// WriteRequestError reports err if it is (or wraps) a *RequestError and
// says whether it did. Handlers call it before their own error mapping.
func WriteRequestError(w http.ResponseWriter, err error) bool {
	var re *RequestError
	if !errors.As(err, &re) {
		return false
	}
	WriteError(w, re.Status, CodeBadRequest, re)
	return true
}

// DecodeJSON reads r's JSON body of at most limit bytes into v. The body
// must be exactly one JSON value (not null) of a request with Content-Type
// application/json, and an object may only have the fields v knows.
// Errors are *RequestError: 413 request.too_large, 415
// request.json_required, or 400 request.body_required,
// request.invalid_json or request.trailing_data.
func DecodeJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	return decodeJSON(w, r, v, limit, false)
}

// DecodeOptionalJSON is DecodeJSON for a body that may be left out: an
// empty body (zero bytes, whatever the Content-Type) leaves v as it is.
func DecodeOptionalJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	return decodeJSON(w, r, v, limit, true)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any, limit int64, optional bool) error {
	// The whole body is read first, so that a body over the limit is
	// refused as such however it is malformed.
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return requestError(http.StatusRequestEntityTooLarge, reason.BodyTooLarge, reason.Params{"size": SizeText(limit)})
		}
		return requestError(http.StatusBadRequest, reason.InvalidJSON, reason.Params{"detail": err.Error()})
	}
	if len(data) == 0 {
		if optional {
			return nil
		}
		return requestError(http.StatusBadRequest, reason.BodyRequired, nil)
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		return requestError(http.StatusUnsupportedMediaType, reason.JSONRequired, nil)
	}
	if trimmed := bytes.TrimSpace(data); len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return requestError(http.StatusBadRequest, reason.BodyRequired, nil)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return requestError(http.StatusBadRequest, reason.InvalidJSON, reason.Params{"detail": err.Error()})
	}
	if _, err := dec.Token(); err != io.EOF {
		return requestError(http.StatusBadRequest, reason.TrailingData, nil)
	}
	return nil
}

// SizeText is a byte count as the reason request.too_large shows it:
// "8 MiB", "16 KiB" or "100 bytes".
func SizeText(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// QueryBool reads the optional boolean query parameter key: absent is
// fallback; otherwise it must appear once, as "true" or "false". Anything
// else is a *RequestError (400 field.boolean): a misspelt flag must not
// pass as its default.
func QueryBool(q url.Values, key string, fallback bool) (bool, error) {
	values, present := q[key]
	if !present {
		return fallback, nil
	}
	if len(values) == 1 {
		if value, valid := ParseBoolFlag(values[0]); valid {
			return value, nil
		}
	}
	return false, requestError(http.StatusBadRequest, reason.FieldBoolean, reason.Params{"field": key})
}

// RequestBool is QueryBool on r's query string, which must parse as a
// whole (CheckQuery): for handlers that do not rely on the router's check.
func RequestBool(r *http.Request, key string, fallback bool) (bool, error) {
	if err := CheckQuery(r); err != nil {
		return false, err
	}
	return QueryBool(r.URL.Query(), key, fallback)
}

// CheckQuery refuses a query string that does not parse as a whole
// (400 request.invalid_query): url.Values drops the malformed pairs, which
// would otherwise read as absent parameters. The router checks every
// API request with it, so handlers may use r.URL.Query().
func CheckQuery(r *http.Request) error {
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
		return requestError(http.StatusBadRequest, reason.InvalidQuery, reason.Params{"detail": err.Error()})
	}
	return nil
}
