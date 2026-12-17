package httpsonly_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grupa-repo/go-kit/httpsonly"
	"github.com/grupa-repo/go-kit/problem"
)

const code = "test_https_required"

// serve runs one request through the middleware and reports whether the inner
// handler ran.
func serve(t *testing.T, req *http.Request) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	reached := false
	h := httpsonly.New(code)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr, reached
}

func request(method, target string, proto ...string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	for _, p := range proto {
		req.Header.Add(httpsonly.HeaderForwardedProto, p)
	}
	return req
}

func TestNoProxyHeaderPassesThroughUntouched(t *testing.T) {
	rr, reached := serve(t, request(http.MethodPost, "http://localhost/api/login"))
	if !reached || rr.Code != http.StatusOK {
		t.Fatalf("reached=%v status=%d, want the handler to run", reached, rr.Code)
	}
	if got := rr.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS %q on a request with no proxy, want none", got)
	}
}

func TestHTTPSPassesThroughWithHSTS(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		rr, reached := serve(t, request(method, "https://api.example/x", "https"))
		if !reached || rr.Code != http.StatusOK {
			t.Errorf("%s: reached=%v status=%d, want the handler to run", method, reached, rr.Code)
		}
		if got := rr.Header().Get("Strict-Transport-Security"); got != httpsonly.HSTS {
			t.Errorf("%s: HSTS %q, want %q", method, got, httpsonly.HSTS)
		}
	}
}

func TestPlainHTTPReadIsRedirected(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rr, reached := serve(t, request(method, "http://api.example/version?x=1", "http"))
		if reached {
			t.Errorf("%s: handler ran for a plain-HTTP request", method)
		}
		if rr.Code != http.StatusPermanentRedirect {
			t.Errorf("%s: status %d, want 308", method, rr.Code)
		}
		if got := rr.Header().Get("Location"); got != "https://api.example/version?x=1" {
			t.Errorf("%s: Location %q, want the same URL on https", method, got)
		}
	}
}

func TestPlainHTTPWriteIsRefused(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		rr, reached := serve(t, request(method, "http://api.example/api/login", "http"))
		if reached {
			t.Errorf("%s: handler ran for a plain-HTTP request", method)
		}
		if rr.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", method, rr.Code)
		}
		if ct := rr.Header().Get("Content-Type"); ct != problem.ContentType {
			t.Errorf("%s: Content-Type %q, want %q", method, ct, problem.ContentType)
		}
		var body problem.Details
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || body.ErrorCode != code {
			t.Errorf("%s: body %s (err %v), want error_code %q", method, rr.Body.String(), err, code)
		}
	}
}

// A WebSocket client does not follow redirects, and its handshake carries the
// token, so it is refused like a write.
func TestPlainHTTPUpgradeIsRefused(t *testing.T) {
	req := request(http.MethodGet, "http://api.example/api/ws", "http")
	req.Header.Set("Connection", "keep-alive, Upgrade")
	req.Header.Set("Upgrade", "websocket")
	rr, reached := serve(t, req)
	if reached || rr.Code != http.StatusForbidden {
		t.Fatalf("reached=%v status=%d, want 403 without reaching the handler", reached, rr.Code)
	}
}

// The last entry is the proxy's own; earlier ones came from the client.
func TestLastForwardedProtoWins(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		want   string
	}{
		{"client claims https, proxy saw http", []string{"https, http"}, "http"},
		{"client claims http, proxy saw https", []string{"http, https"}, "https"},
		{"repeated header", []string{"https", "http"}, "http"},
		{"case and spaces", []string{"  HTTPS "}, "https"},
		{"absent", nil, ""},
	}
	for _, tc := range cases {
		if got := httpsonly.Scheme(request(http.MethodGet, "/", tc.values...)); got != tc.want {
			t.Errorf("%s: Scheme = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSpoofedHTTPSOverPlainHTTPIsRefused(t *testing.T) {
	rr, reached := serve(t, request(http.MethodPost, "http://api.example/api/login", "https, http"))
	if reached || rr.Code != http.StatusForbidden {
		t.Fatalf("reached=%v status=%d, want 403", reached, rr.Code)
	}
}
