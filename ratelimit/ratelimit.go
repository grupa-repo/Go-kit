// Package ratelimit refuses a caller that sends requests faster than a set
// rate, with 429 and a Retry-After header.
//
// Each key (a user ID, an IP address) gets a token bucket: it holds up to
// Burst requests and refills one every Every. A burst, such as an app opening
// and loading every screen at once, spends tokens it has saved; a steady flood
// runs the bucket dry and is refused until it refills.
//
// Counts live in memory, in one process. Two instances of a service each count
// on their own, so the limit a caller meets is per instance, and a restart
// forgets every count. That fits a service on one dyno; a service that scales
// out needs a shared store instead.
package ratelimit

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grupa-repo/go-kit/problem"
)

// Rate is how much a key may send: up to Burst requests at once, and one more
// every Every after that. Burst 60 with Every 200ms allows 60 at once, then 5 a
// second.
type Rate struct {
	Burst int
	Every time.Duration
}

// sweepInterval is how often a Limiter forgets keys whose buckets have refilled
// completely. A full bucket behaves exactly like a missing one, so dropping it
// changes no answer; it only stops the map growing with every caller ever seen.
const sweepInterval = time.Minute

// Limiter counts requests per key. The zero value is not usable; call New. It
// is safe for concurrent use.
type Limiter struct {
	rate Rate
	now  func() time.Time

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

// New returns a Limiter for r. It panics if Burst is below 1 or Every is not
// positive, since either would refuse everything or nothing.
func New(r Rate) *Limiter {
	if r.Burst < 1 || r.Every <= 0 {
		panic("ratelimit: Rate needs Burst >= 1 and Every > 0")
	}
	l := &Limiter{rate: r, now: time.Now, buckets: make(map[string]*bucket)}
	l.lastSweep = l.now()
	return l
}

// Allow spends one token from key's bucket. It reports whether there was one,
// and when there was not, how long until there will be.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if now.Sub(l.lastSweep) >= sweepInterval {
		l.sweep(now)
	}

	b, found := l.buckets[key]
	if !found {
		b = &bucket{tokens: float64(l.rate.Burst), at: now}
		l.buckets[key] = b
	}
	b.tokens = l.refilled(b, now)
	b.at = now

	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	missing := 1 - b.tokens
	return false, time.Duration(math.Ceil(missing * float64(l.rate.Every)))
}

// refilled is b's token count at now, capped at Burst. A clock that steps back
// adds nothing rather than taking tokens away.
func (l *Limiter) refilled(b *bucket, now time.Time) float64 {
	elapsed := now.Sub(b.at)
	if elapsed <= 0 {
		return b.tokens
	}
	return min(float64(l.rate.Burst), b.tokens+float64(elapsed)/float64(l.rate.Every))
}

func (l *Limiter) sweep(now time.Time) {
	for key, b := range l.buckets {
		if l.refilled(b, now) >= float64(l.rate.Burst) {
			delete(l.buckets, key)
		}
	}
	l.lastSweep = now
}

// Title and Detail are the problem body of a refusal. The error code is the
// caller's, since each service keeps its own error_code style.
const (
	Title  = "Too many requests"
	Detail = "slow down and retry after the number of seconds in Retry-After"
)

// Middleware refuses a request whose key has run out of tokens, with 429, a
// Retry-After header in whole seconds (at least 1) and a problem body carrying
// errorCode.
//
// key picks the bucket for a request. An empty key is not limited, so one
// middleware can skip requests it should not count, such as a route with its
// own credential.
func Middleware(l *Limiter, key func(*http.Request) string, errorCode string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			k := key(r)
			if k == "" {
				next.ServeHTTP(w, r)
				return
			}
			if ok, wait := l.Allow(k); !ok {
				Refuse(w, wait, errorCode)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Refuse writes the 429 that Middleware sends, for a handler that checks a
// Limiter itself, such as one keyed on something only the handler knows.
func Refuse(w http.ResponseWriter, retryAfter time.Duration, errorCode string) {
	secs := int(math.Ceil(retryAfter.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(max(secs, 1)))
	problem.Write(w, http.StatusTooManyRequests, problem.New(errorCode, Title, Detail))
}

// HeaderForwardedFor is the header a proxy names the client's address in.
const HeaderForwardedFor = "X-Forwarded-For"

// ClientIP returns the address the request came from: the last entry of
// X-Forwarded-For when there is one, and the connection's remote address
// otherwise.
//
// The last entry is the one the proxy in front added, which is Heroku's router
// for these services. Anything before it came from the client and can say
// whatever the client likes, so trusting an earlier entry would let a caller
// pick its own bucket. This is the rule auth-service applies (ASP.NET
// ForwardedHeaders with its default limit of 1). Behind a second proxy, such as
// a CDN, the last entry is that proxy's address, and this needs revisiting.
func ClientIP(r *http.Request) string {
	if values := r.Header.Values(HeaderForwardedFor); len(values) > 0 {
		parts := strings.Split(values[len(values)-1], ",")
		if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
