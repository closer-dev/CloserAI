package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

type Result struct {
	Resolved      bool   `json:"resolved"`
	Category      string `json:"category"`
	Sentiment     string `json:"sentiment"`
	Summary       string `json:"summary"`
	NeedsFollowup bool   `json:"needs_followup"`
}

var errInvalid = errors.New("invalid_result")

// Parse rejects missing fields, nulls, unknown keys and trailing output.
func Parse(raw string) (Result, error) {
	var r Result
	if len(raw) > 16384 || !utf8.ValidString(raw) {
		return r, errInvalid
	}
	// Inspect keys before decoding the struct: encoding/json otherwise accepts
	// duplicate keys and case-insensitive field names.
	keys := json.NewDecoder(strings.NewReader(raw))
	token, err := keys.Token()
	if err != nil || token != json.Delim('{') {
		return r, errInvalid
	}
	fields := map[string]json.RawMessage{}
	for keys.More() {
		token, err := keys.Token()
		if err != nil {
			return r, errInvalid
		}
		key, ok := token.(string)
		if !ok {
			return r, errInvalid
		}
		if _, duplicate := fields[key]; duplicate {
			return r, errInvalid
		}
		var value json.RawMessage
		if keys.Decode(&value) != nil {
			return r, errInvalid
		}
		fields[key] = value
	}
	if _, err := keys.Token(); err != nil || len(fields) != 5 {
		return r, errInvalid
	}
	for _, key := range []string{"resolved", "category", "sentiment", "summary", "needs_followup"} {
		v, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return r, errInvalid
		}
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil {
		return Result{}, errInvalid
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return Result{}, errInvalid
	}
	if strings.TrimSpace(r.Category) == "" || utf8.RuneCountInString(r.Category) > 100 || strings.TrimSpace(r.Summary) == "" || utf8.RuneCountInString(r.Summary) > 2000 || strings.ContainsRune(r.Category+r.Summary, 0) {
		return Result{}, errInvalid
	}
	if r.Sentiment != "positive" && r.Sentiment != "neutral" && r.Sentiment != "negative" {
		return Result{}, errInvalid
	}
	return r, nil
}
