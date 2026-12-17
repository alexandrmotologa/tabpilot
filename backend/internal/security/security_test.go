package security

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsBlockedIP(t *testing.T) {
	cases := []struct {
		ip        string
		allowLoc  bool
		wantBlock bool
	}{
		{"127.0.0.1", false, true},
		{"127.0.0.1", true, false},
		{"::1", false, true},
		{"::1", true, false},
		{"10.0.0.5", true, true},
		{"172.16.10.2", true, true},
		{"192.168.1.50", true, true},
		{"169.254.169.254", true, true},
		{"100.64.0.1", true, true},
		{"0.0.0.0", true, true},
		{"8.8.8.8", false, false},
	}

	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		got := IsBlockedIP(ip, tc.allowLoc)
		if got != tc.wantBlock {
			t.Errorf("IsBlockedIP(%s, allowLocal=%v) = %v, want %v", tc.ip, tc.allowLoc, got, tc.wantBlock)
		}
	}
}

func TestValidateWebhookURL(t *testing.T) {
	if _, err := ValidateWebhookURL("file:///etc/passwd", true); err == nil {
		t.Fatal("expected file:// scheme to be rejected")
	}
	if _, err := ValidateWebhookURL("http://169.254.169.254/latest/meta-data", true); err == nil {
		t.Fatal("expected AWS metadata endpoint to be blocked even with allowLocal=true")
	}
	if _, err := ValidateWebhookURL("http://127.0.0.1:8787/api/test-receiver", false); err == nil {
		t.Fatal("expected loopback to be blocked when allowLocal=false")
	}
	if _, err := ValidateWebhookURL("http://127.0.0.1:8787/api/test-receiver", true); err != nil {
		t.Fatalf("expected loopback to be allowed when allowLocal=true: %v", err)
	}
	if _, err := ValidateWebhookURL("http://192.168.1.2/hook", true); err == nil {
		t.Fatal("expected RFC1918 private network to remain blocked when allowLocal=true")
	}
	if _, err := ValidateWebhookURL("http://host.docker.internal/hook", true); err == nil {
		t.Fatal("expected .internal host to remain blocked")
	}
}

func TestAuthMiddleware(t *testing.T) {
	h := AuthMiddleware("secret-token-123", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Unprotected health endpoint remains accessible.
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	recHealth := httptest.NewRecorder()
	h.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/health, got %d", recHealth.Code)
	}

	// Missing token on /api/deliveries returns 401.
	reqNoAuth := httptest.NewRequest(http.MethodGet, "/api/deliveries", nil)
	recNoAuth := httptest.NewRecorder()
	h.ServeHTTP(recNoAuth, reqNoAuth)
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on missing token, got %d", recNoAuth.Code)
	}

	// Valid Bearer token succeeds.
	reqAuth := httptest.NewRequest(http.MethodGet, "/api/deliveries", nil)
	reqAuth.Header.Set("Authorization", "Bearer secret-token-123")
	recAuth := httptest.NewRecorder()
	h.ServeHTTP(recAuth, reqAuth)
	if recAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid Bearer token, got %d", recAuth.Code)
	}
}

func TestRedactCreditCards(t *testing.T) {
	// Luhn-valid test card 4111 1111 1111 1111
	out := RedactCreditCards("Card: 4111 1111 1111 1111 and Order ORD-9921")
	if out != "Card: [REDACTED_CARD] and Order ORD-9921" {
		t.Fatalf("unexpected redaction result: %q", out)
	}
}

func TestCORSMiddleware(t *testing.T) {
	h := CORSMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Header.Set("Origin", "chrome-extension://abcdef123456")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "chrome-extension://abcdef123456" {
		t.Fatalf("expected extension origin CORS header, got %q", got)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req2.Header.Set("Origin", "https://evil.example.com")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected untrusted origin to have no CORS header, got %q", got)
	}
}
