// Package httpjson reads and writes JSON request and response bodies.
package httpjson

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/grupa-repo/go-kit/problem"
)

// MaxBodyBytes is the largest request body Decode will read.
const MaxBodyBytes = 1 << 20 // 1 MiB

var (
	// ErrNoBody means the request carried no body at all.
	ErrNoBody = errors.New("httpjson: missing request body")
	// ErrTooLarge means the body was longer than MaxBodyBytes.
	ErrTooLarge = errors.New("httpjson: request body too large")
)

// Write sends v as a JSON response with the given status.
func Write(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

// LimitBodies is middleware that caps every request body at max bytes, for a
// service whose handlers read bodies themselves rather than through Decode.
//
// A request that declares a longer body (Content-Length) gets 413 with a
// problem body carrying errorCode, before the handler runs. Any other body is
// wrapped in http.MaxBytesReader, so a handler reading past max gets an error
// instead of more data, and the server closes the connection after the
// response. The handler answers that the way it answers any unreadable body.
//
// errorCode is the caller's, since each service keeps its own style.
func LimitBodies(max int64, errorCode string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > max {
				problem.Write(w, http.StatusRequestEntityTooLarge, problem.New(errorCode,
					"Request body too large", "the request body is over the size limit"))
				return
			}
			if r.Body != nil && r.Body != http.NoBody {
				r.Body = http.MaxBytesReader(w, r.Body, max)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Decode reads the request body into v.
//
// It returns ErrNoBody for a request without one and ErrTooLarge past
// MaxBodyBytes; any other error is the decoder's. The decoder's text names Go
// struct fields, so log it and answer with a fixed message.
func Decode(r *http.Request, v any) error {
	if r.Body == nil || r.Body == http.NoBody {
		return ErrNoBody
	}
	err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, MaxBodyBytes)).Decode(v)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return ErrTooLarge
	}
	return err
}
