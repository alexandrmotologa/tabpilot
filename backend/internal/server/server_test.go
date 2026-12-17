package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/alexandrmotologa/tabpilot/backend/internal/ai"
	"github.com/alexandrmotologa/tabpilot/backend/internal/relay"
	"github.com/alexandrmotologa/tabpilot/backend/internal/security"
	"github.com/alexandrmotologa/tabpilot/backend/internal/store"
)

func TestServerEndToEndFailureAndReplay(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "server.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ext := ai.NewExtractor(ai.Config{Provider: "none", RateLimiter: security.NewRateLimiter(30)})
	rel := relay.NewService(st, "unit-secret", true)
	srv := New(st, ext, rel, true, "")

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Verify embedded UI serves 200.
	respUI, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	respUI.Body.Close()
	if respUI.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from embedded UI, got %d", respUI.StatusCode)
	}

	// Set test receiver to 503 mode.
	modeBody, _ := json.Marshal(map[string]string{"mode": "503"})
	respMode, err := http.Post(ts.URL+"/api/test-receiver/mode", "application/json", bytes.NewReader(modeBody))
	if err != nil {
		t.Fatal(err)
	}
	respMode.Body.Close()

	// Dispatch to test-receiver -> expect 202 RETRYING.
	dispatchBody, _ := json.Marshal(map[string]any{
		"targetUrl": ts.URL + "/api/test-receiver",
		"schemaId":  "SUPPORT_ESCALATION",
		"pageUrl":   "https://support.example.test/tickets/INC-404",
		"pageTitle": "INC-404",
		"payload": map[string]any{
			"customerEmail":   "ops@customer.test",
			"severity":        "P1",
			"orderOrTicketId": "INC-404",
			"issueSummary":    "Webhook timeout during batch sync",
		},
	})
	respDisp, err := http.Post(ts.URL+"/api/dispatch", "application/json", bytes.NewReader(dispatchBody))
	if err != nil {
		t.Fatal(err)
	}
	var dispOut relay.DispatchResult
	_ = json.NewDecoder(respDisp.Body).Decode(&dispOut)
	respDisp.Body.Close()
	if respDisp.StatusCode != http.StatusAccepted || dispOut.Delivery.Status != store.StatusRetrying {
		t.Fatalf("expected 202 RETRYING, got status=%d delivery=%s", respDisp.StatusCode, dispOut.Delivery.Status)
	}

	// Switch test receiver to 200 and trigger manual replay.
	mode200, _ := json.Marshal(map[string]string{"mode": "200"})
	respMode2, err := http.Post(ts.URL+"/api/test-receiver/mode", "application/json", bytes.NewReader(mode200))
	if err != nil {
		t.Fatal(err)
	}
	respMode2.Body.Close()

	respRep, err := http.Post(ts.URL+"/api/replay/"+dispOut.Delivery.ID, "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	var repOut relay.DispatchResult
	_ = json.NewDecoder(respRep.Body).Decode(&repOut)
	respRep.Body.Close()
	if repOut.Delivery.Status != store.StatusDelivered {
		t.Fatalf("expected DELIVERED after replay, got %s", repOut.Delivery.Status)
	}

	// Check n8n template export.
	respN8N, err := http.Get(ts.URL + "/api/n8n/CRM_LEAD")
	if err != nil {
		t.Fatal(err)
	}
	respN8N.Body.Close()
	if respN8N.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /api/n8n/CRM_LEAD, got %d", respN8N.StatusCode)
	}
}
