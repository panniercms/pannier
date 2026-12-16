// Package jsonbody decodes a request's JSON body exactly as the client sent
// it.
//
// Since Laravel Go v0.4.0, r.JSON and r.JSONInto apply the request's input
// transforms, and an application's default global middleware include
// TrimStrings and ConvertEmptyStrings. Pannier stores what an editor or a
// client wrote: a text value's spaces (between rich text nodes too), and an
// empty string as an empty string, never null. Global middleware cannot be
// left out per route, and Pannier does not own the application's list, so
// its handlers read the body here instead (ADR 0001, note of 2026-12-16).
package jsonbody

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"go.laravel.com/web"
)

// Decode unmarshals r's JSON body into a new T, untransformed, and leaves
// r.Body readable again. Like r.JSON it answers 400 for an empty, unreadable
// or malformed body, and the request's body limits still apply.
func Decode[T any](r *web.Request) (T, error) {
	var dst T
	err := Into(r, &dst)
	return dst, err
}

// Into is Decode into an existing value.
func Into(r *web.Request, dst any) error {
	if r.Body == nil || r.Body == http.NoBody {
		return &web.Error{Status: http.StatusBadRequest, Message: "The request body is empty."}
	}
	raw, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if err != nil {
		if e, ok := errors.AsType[*web.Error](err); ok {
			return e
		}
		return &web.Error{Status: http.StatusBadRequest, Message: "The request body could not be read.", Err: err}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return &web.Error{Status: http.StatusBadRequest, Message: "The request body is empty."}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return &web.Error{Status: http.StatusBadRequest, Message: "The request body must be valid JSON.", Err: err}
	}
	return nil
}
