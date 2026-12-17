package security

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const MaxPayloadBytes = 256 * 1024 // 256 KB

var (
	ErrBlockedHost   = errors.New("target host resolves to a blocked private, loopback, or metadata IP range")
	ErrInvalidScheme = errors.New("webhook URL must use http or https scheme")
)

var (
	extraPrivatePrefixes = mustParsePrefixes([]string{
		"100.64.0.0/10", // Carrier-grade NAT (RFC 6598)
		"192.0.0.0/24",  // IETF Protocol Assignments
		"192.0.2.0/24",  // TEST-NET-1
		"198.18.0.0/15", // Benchmarking
		"198.51.100.0/24",
		"203.0.113.0/24",
	})
	ccNumberPattern = regexp.MustCompile(`\b(?:\d[ -]*?){13,19}\b`)
)

func mustParsePrefixes(cidrs []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// IsBlockedIP checks whether addr falls inside loopback, private, link-local,
// CGNAT, unspecified, or multicast address spaces.
func IsBlockedIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()

	if addr.IsLoopback() {
		return !allowLoopback
	}
	if addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	for _, p := range extraPrivatePrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ValidateWebhookURL parses and validates the target webhook URL, performing
// immediate DNS resolution checks against SSRF targets.
func ValidateWebhookURL(raw string, allowLocal bool) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("invalid webhook URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, ErrInvalidScheme
	}
	host := parsed.Hostname()
	if host == "" {
		return nil, errors.New("webhook URL is missing host")
	}

	lowerHost := strings.ToLower(host)
	if lowerHost == "metadata.google.internal" || strings.HasSuffix(lowerHost, ".internal") {
		if !allowLocal || lowerHost != "host.docker.internal" {
			return nil, ErrBlockedHost
		}
	}

	if ip := net.ParseIP(host); ip != nil {
		if IsBlockedIP(ip, allowLocal) {
			return nil, ErrBlockedHost
		}
		return parsed, nil
	}

	if lowerHost == "localhost" {
		if !allowLocal {
			return nil, ErrBlockedHost
		}
		return parsed, nil
	}

	ips, err := net.LookupIP(host)
	if err != nil {
		return nil, fmt.Errorf("resolve webhook host %q: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("webhook host %q returned no IP addresses", host)
	}
	for _, ip := range ips {
		if IsBlockedIP(ip, allowLocal) {
			return nil, ErrBlockedHost
		}
	}
	return parsed, nil
}

// NewSafeHTTPClient returns an HTTP client that enforces SSRF checks at dial time
// to eliminate DNS rebinding TOCTOU windows.
func NewSafeHTTPClient(allowLocal bool, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(network, address string, c syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return ErrBlockedHost
			}
			if IsBlockedIP(ip, allowLocal) {
				return ErrBlockedHost
			}
			return nil
		},
	}

	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("stopped after 3 redirects")
			}
			_, err := ValidateWebhookURL(req.URL.String(), allowLocal)
			return err
		},
	}
}

// RateLimiter provides a sliding token bucket per minute for LLM requests.
type RateLimiter struct {
	mu          sync.Mutex
	limitPerMin int
	timestamps  []time.Time
}

func NewRateLimiter(limitPerMin int) *RateLimiter {
	if limitPerMin <= 0 {
		limitPerMin = 30
	}
	return &RateLimiter{limitPerMin: limitPerMin}
}

func (r *RateLimiter) Allow() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-time.Minute)
	kept := r.timestamps[:0]
	for _, ts := range r.timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	r.timestamps = kept
	if len(r.timestamps) >= r.limitPerMin {
		return false
	}
	r.timestamps = append(r.timestamps, now)
	return true
}

// RedactCreditCards masks 13-19 digit Luhn-valid sequences to prevent accidental
// credit card leakage into logs or LLM prompts.
func RedactCreditCards(text string) string {
	return ccNumberPattern.ReplaceAllStringFunc(text, func(match string) string {
		digits := make([]byte, 0, len(match))
		for i := 0; i < len(match); i++ {
			if match[i] >= '0' && match[i] <= '9' {
				digits = append(digits, match[i])
			}
		}
		if len(digits) < 13 || len(digits) > 19 {
			return match
		}
		if luhnValid(digits) {
			return "[REDACTED_CARD]"
		}
		return match
	})
}

func luhnValid(digits []byte) bool {
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		n := int(digits[i] - '0')
		if alt {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		alt = !alt
	}
	return sum%10 == 0
}

// IsAllowedOrigin restricts CORS to Chrome extensions and local loopback UI.
func IsAllowedOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	if strings.HasPrefix(origin, "chrome-extension://") {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return (u.Scheme == "http" || u.Scheme == "https") && (host == "127.0.0.1" || host == "localhost")
}

func CORSMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if IsAllowedOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-TabPilot-Token")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// AuthMiddleware enforces TABPILOT_API_TOKEN on API routes when configured.
func AuthMiddleware(token string, next http.Handler) http.Handler {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/health" || r.URL.Path == "/api/test-receiver" {
			next.ServeHTTP(w, r)
			return
		}
		// Requests originating directly from the embedded localhost console UI
		// without an extension origin can still inspect/replay if SameSite localhost.
		provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if provided == "" {
			provided = r.Header.Get("X-TabPilot-Token")
		}
		if subtle.ConstantTimeCompare([]byte(provided), []byte(trimmed)) != 1 {
			http.Error(w, `{"error":"unauthorized: missing or invalid API token"}`, http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ReadBoundedBody wraps r.Body with MaxBytesReader.
func ReadBoundedBody(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	_ = ctx
	r.Body = http.MaxBytesReader(w, r.Body, MaxPayloadBytes)
}
