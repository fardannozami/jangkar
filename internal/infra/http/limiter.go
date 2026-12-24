package http

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// limiter is a token bucket per client, kept in memory.
type limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	burst   float64
	perSec  float64
	now     func() time.Time
	swept   time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// maxClients bounds memory when many addresses hit the server.
const maxClients = 10_000

func newLimiter(perMinute int, now func() time.Time) *limiter {
	return &limiter{
		buckets: map[string]*bucket{}, now: now, swept: now(),
		burst: float64(perMinute), perSec: float64(perMinute) / 60,
	}
}

// take spends one token and returns 0, or how long to wait for the next one.
func (l *limiter) take(client string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.swept) > time.Minute || len(l.buckets) >= maxClients {
		for k, b := range l.buckets {
			// A bucket that is full again carries no information.
			if b.tokens+now.Sub(b.last).Seconds()*l.perSec >= l.burst {
				delete(l.buckets, k)
			}
		}
		l.swept = now
	}

	b := l.buckets[client]
	if b == nil {
		if len(l.buckets) >= maxClients {
			return time.Minute
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[client] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.perSec)
	b.last = now
	if b.tokens < 1 {
		return time.Duration((1 - b.tokens) / l.perSec * float64(time.Second))
	}
	b.tokens--
	return 0
}

// clientIP identifies the client. X-Forwarded-For counts only behind a trusted
// proxy, and then only its last entry, which that proxy appended itself.
func clientIP(r *http.Request, trustProxy bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if trustProxy {
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			parts := strings.Split(xff[len(xff)-1], ",")
			host = strings.TrimSpace(parts[len(parts)-1])
		}
	}
	if ap, err := netip.ParseAddrPort(host); err == nil { // some proxies add the port
		host = ap.Addr().String()
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		// One IPv6 customer usually controls a whole /64.
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}
