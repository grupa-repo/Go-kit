package ratelimit_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/grupa-repo/go-kit/problem"
	"github.com/grupa-repo/go-kit/ratelimit"
)

// clock is a settable time source.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newLimiter(t *testing.T, r ratelimit.Rate) (*ratelimit.Limiter, *clock) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	l := ratelimit.New(r)
	l.SetClock(c.now)
	return l, c
}

func TestBurstIsAllowedThenRefused(t *testing.T) {
	l, _ := newLimiter(t, ratelimit.Rate{Burst: 3, Every: time.Second})
	for i := range 3 {
		if ok, _ := l.Allow("u1"); !ok {
			t.Fatalf("request %d of the burst refused", i+1)
		}
	}
	ok, wait := l.Allow("u1")
	if ok {
		t.Fatal("request past the burst allowed")
	}
	if wait != time.Second {
		t.Errorf("retryAfter %v, want 1s", wait)
	}
}

func TestBucketRefillsAtTheRate(t *testing.T) {
	l, c := newLimiter(t, ratelimit.Rate{Burst: 2, Every: time.Second})
	l.Allow("u1")
	l.Allow("u1")
	c.advance(500 * time.Millisecond)
	ok, wait := l.Allow("u1")
	if ok {
		t.Fatal("allowed after half a refill")
	}
	if wait != 500*time.Millisecond {
		t.Errorf("retryAfter %v, want 500ms", wait)
	}
	c.advance(500 * time.Millisecond)
	if ok, _ := l.Allow("u1"); !ok {
		t.Fatal("refused after a full refill")
	}
}

func TestRefillStopsAtBurst(t *testing.T) {
	l, c := newLimiter(t, ratelimit.Rate{Burst: 2, Every: time.Second})
	l.Allow("u1")
	c.advance(time.Hour)
	for i := range 2 {
		if ok, _ := l.Allow("u1"); !ok {
			t.Fatalf("request %d refused after a long idle", i+1)
		}
	}
	if ok, _ := l.Allow("u1"); ok {
		t.Fatal("idle time saved more than Burst")
	}
}

func TestKeysAreCountedSeparately(t *testing.T) {
	l, _ := newLimiter(t, ratelimit.Rate{Burst: 1, Every: time.Minute})
	l.Allow("u1")
	if ok, _ := l.Allow("u2"); !ok {
		t.Fatal("u2 refused because u1 spent its token")
	}
}

func TestClockSteppingBackAddsNothing(t *testing.T) {
	l, c := newLimiter(t, ratelimit.Rate{Burst: 1, Every: time.Minute})
	l.Allow("u1")
	c.advance(-time.Hour)
	if ok, _ := l.Allow("u1"); ok {
		t.Fatal("a clock step backwards refilled the bucket")
	}
}

func TestSweepForgetsOnlyFullBuckets(t *testing.T) {
	l, c := newLimiter(t, ratelimit.Rate{Burst: 2, Every: 10 * time.Minute})
	l.Allow("idle")
	c.advance(10 * time.Minute) // "idle" is full again
	l.Allow("busy")
	l.Allow("busy")
	c.advance(time.Minute) // past the sweep interval; "busy" is still short
	l.Allow("trigger")
	if got := l.Keys(); got != 2 {
		t.Fatalf("%d keys after the sweep, want 2 (busy, trigger)", got)
	}
	if ok, _ := l.Allow("busy"); ok {
		t.Fatal("sweep reset a bucket that was not full")
	}
}

func TestNewRejectsAnUnusableRate(t *testing.T) {
	for _, r := range []ratelimit.Rate{{Burst: 0, Every: time.Second}, {Burst: 1, Every: 0}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("New(%+v) did not panic", r)
				}
			}()
			ratelimit.New(r)
		}()
	}
}

func TestConcurrentUseSpendsEachTokenOnce(t *testing.T) {
	l, _ := newLimiter(t, ratelimit.Rate{Burst: 50, Every: time.Hour})
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		allowed int
	)
	for range 200 {
		wg.Go(func() {
			if ok, _ := l.Allow("u1"); ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if allowed != 50 {
		t.Fatalf("%d allowed, want exactly the burst of 50", allowed)
	}
}

func TestMiddlewareRefusesWith429AndRetryAfter(t *testing.T) {
	l, _ := newLimiter(t, ratelimit.Rate{Burst: 1, Every: 90 * time.Second})
	mw := ratelimit.Middleware(l, func(*http.Request) string { return "u1" }, "test_rate_limited")

	for i, want := range []int{http.StatusOK, http.StatusTooManyRequests} {
		reached := false
		rr := httptest.NewRecorder()
		mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/x", nil))

		if rr.Code != want {
			t.Fatalf("request %d: status %d, want %d", i+1, rr.Code, want)
		}
		if want == http.StatusOK {
			continue
		}
		if reached {
			t.Error("refused request reached the handler")
		}
		if got := rr.Header().Get("Retry-After"); got != "90" {
			t.Errorf("Retry-After %q, want 90", got)
		}
		if got := rr.Header().Get("Content-Type"); got != problem.ContentType {
			t.Errorf("Content-Type %q, want %q", got, problem.ContentType)
		}
		var body problem.Details
		if err := json.NewDecoder(rr.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.ErrorCode != "test_rate_limited" || body.Title != ratelimit.Title {
			t.Errorf("body %+v", body)
		}
	}
}

func TestMiddlewareSkipsAnEmptyKey(t *testing.T) {
	l, _ := newLimiter(t, ratelimit.Rate{Burst: 1, Every: time.Hour})
	mw := ratelimit.Middleware(l, func(*http.Request) string { return "" }, "c")
	for i := range 5 {
		rr := httptest.NewRecorder()
		mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/x", nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("request %d with no key: status %d", i+1, rr.Code)
		}
	}
	if got := l.Keys(); got != 0 {
		t.Errorf("%d keys counted for unkeyed requests", got)
	}
}

func TestRefuseRoundsRetryAfterUpToOneSecond(t *testing.T) {
	for _, tc := range []struct {
		wait time.Duration
		want string
	}{{0, "1"}, {10 * time.Millisecond, "1"}, {1500 * time.Millisecond, "2"}, {5 * time.Minute, "300"}} {
		rr := httptest.NewRecorder()
		ratelimit.Refuse(rr, tc.wait, "c")
		if got := rr.Header().Get("Retry-After"); got != tc.want {
			t.Errorf("wait %v: Retry-After %q, want %q", tc.wait, got, tc.want)
		}
	}
}

func TestClientIP(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers []string
		remote  string
		want    string
	}{
		{"no header uses the connection", nil, "10.0.0.7:5555", "10.0.0.7"},
		{"one entry", []string{"203.0.113.9"}, "10.0.0.7:5555", "203.0.113.9"},
		{"the proxy's entry wins over the client's", []string{"1.2.3.4, 203.0.113.9"}, "10.0.0.7:5555", "203.0.113.9"},
		{"the last header wins", []string{"1.2.3.4", "198.51.100.2"}, "10.0.0.7:5555", "198.51.100.2"},
		{"an empty last entry falls back", []string{"1.2.3.4, "}, "10.0.0.7:5555", "10.0.0.7"},
		{"a remote address without a port", nil, "10.0.0.7", "10.0.0.7"},
		{"IPv6", []string{"2001:db8::1"}, "[::1]:5555", "2001:db8::1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			req.RemoteAddr = tc.remote
			for _, h := range tc.headers {
				req.Header.Add(ratelimit.HeaderForwardedFor, h)
			}
			if got := ratelimit.ClientIP(req); got != tc.want {
				t.Errorf("ClientIP = %q, want %q", got, tc.want)
			}
		})
	}
}
