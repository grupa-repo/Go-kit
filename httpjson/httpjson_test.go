package httpjson_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/grupa-repo/go-kit/httpjson"
)

type payload struct {
	Name string `json:"name"`
}

func TestWrite(t *testing.T) {
	rr := httptest.NewRecorder()
	if err := httpjson.Write(rr, http.StatusCreated, payload{Name: "groceries"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if rr.Code != http.StatusCreated {
		t.Errorf("status = %d, want %d", rr.Code, http.StatusCreated)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if got := strings.TrimSpace(rr.Body.String()); got != `{"name":"groceries"}` {
		t.Errorf("body = %s", got)
	}
}

func TestDecode(t *testing.T) {
	var p payload
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"groceries"}`))
	if err := httpjson.Decode(req, &p); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if p.Name != "groceries" {
		t.Errorf("Name = %q, want groceries", p.Name)
	}
}

func TestDecodeErrors(t *testing.T) {
	t.Run("no body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		if err := httpjson.Decode(req, &payload{}); !errors.Is(err, httpjson.ErrNoBody) {
			t.Errorf("err = %v, want ErrNoBody", err)
		}
	})
	t.Run("nil body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Body = nil
		if err := httpjson.Decode(req, &payload{}); !errors.Is(err, httpjson.ErrNoBody) {
			t.Errorf("err = %v, want ErrNoBody", err)
		}
	})
	t.Run("malformed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":`))
		err := httpjson.Decode(req, &payload{})
		if err == nil || errors.Is(err, httpjson.ErrNoBody) || errors.Is(err, httpjson.ErrTooLarge) {
			t.Errorf("err = %v, want the decoder's error", err)
		}
	})
	t.Run("wrong type", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":5}`))
		if err := httpjson.Decode(req, &payload{}); err == nil {
			t.Error("a number in a string field should not decode")
		}
	})
	t.Run("too large", func(t *testing.T) {
		body := `{"name":"` + strings.Repeat("a", httpjson.MaxBodyBytes) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		if err := httpjson.Decode(req, &payload{}); !errors.Is(err, httpjson.ErrTooLarge) {
			t.Errorf("err = %v, want ErrTooLarge", err)
		}
	})
}

func TestLimitBodies(t *testing.T) {
	const max = 16
	mw := httpjson.LimitBodies(max, "test_body_too_large")
	// serve runs body through the middleware into a handler that reads it all,
	// as task-api's io.ReadAll does.
	serve := func(body string, chunked bool) (*httptest.ResponseRecorder, bool, error) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		if chunked {
			req.ContentLength = -1
		}
		var (
			reached bool
			readErr error
		)
		rr := httptest.NewRecorder()
		mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			_, readErr = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rr, req)
		return rr, reached, readErr
	}

	t.Run("a declared body over the cap is refused before the handler", func(t *testing.T) {
		rr, reached, _ := serve(strings.Repeat("a", max+1), false)
		if reached || rr.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("reached=%v status=%d, want 413 without the handler", reached, rr.Code)
		}
		if !strings.Contains(rr.Body.String(), `"error_code":"test_body_too_large"`) {
			t.Errorf("body %s", rr.Body.String())
		}
	})
	t.Run("an undeclared body over the cap stops at the cap", func(t *testing.T) {
		_, reached, err := serve(strings.Repeat("a", max+1), true)
		var tooLarge *http.MaxBytesError
		if !reached || !errors.As(err, &tooLarge) {
			t.Fatalf("reached=%v err=%v, want the handler to see MaxBytesError", reached, err)
		}
	})
	t.Run("a body at the cap passes", func(t *testing.T) {
		rr, _, err := serve(strings.Repeat("a", max), true)
		if err != nil || rr.Code != http.StatusOK {
			t.Fatalf("status=%d err=%v", rr.Code, err)
		}
	})
	t.Run("no body passes", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rr := httptest.NewRecorder()
		mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status=%d", rr.Code)
		}
	})
}
