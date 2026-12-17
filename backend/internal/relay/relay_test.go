package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/alexandrmotologa/tabpilot/backend/internal/schemas"
	"github.com/alexandrmotologa/tabpilot/backend/internal/store"
)

func TestDispatchIdempotencyAndReplay(t *testing.T) {
	var hits atomic.Int32
	var lastSig string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		lastSig = r.Header.Get("X-TabPilot-Signature")
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"upstream 503"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()

	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := NewService(st, "test-secret", true)
	req := DispatchRequest{
		TargetURL: ts.URL,
		SchemaID:  schemas.SchemaCRMLead,
		PageURL:   "https://example.test/lead",
		PageTitle: "Lead",
		Payload: map[string]any{
			"fullName": "Alex Doe",
			"email":    "alex@example.test",
		},
	}

	// 1. First dispatch hits 503 -> enters RETRYING queue.
	res1, err := svc.Dispatch(context.Background(), req)
	if err != nil {
		t.Fatalf("dispatch 1 failed: %v", err)
	}
	if res1.Delivery.Status != store.StatusRetrying {
		t.Fatalf("expected RETRYING after 503, got %s", res1.Delivery.Status)
	}
	if lastSig == "" {
		t.Fatal("expected X-TabPilot-Signature header to be sent")
	}

	// 2. Duplicate accidental click returns existing delivery without hitting target again.
	resDup, err := svc.Dispatch(context.Background(), req)
	if err != nil {
		t.Fatalf("duplicate dispatch failed: %v", err)
	}
	if !resDup.Deduplicated || resDup.Delivery.ID != res1.Delivery.ID {
		t.Fatalf("expected deduplicated delivery %s, got %+v", res1.Delivery.ID, resDup)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected target hit count 1 after duplicate click, got %d", hits.Load())
	}

	// 3. Manual replay with edited payload succeeds (200 OK -> DELIVERED).
	resReplay, err := svc.Replay(context.Background(), res1.Delivery.ID, map[string]any{
		"fullName": "Alex Doe",
		"email":    "alex.updated@example.test",
	})
	if err != nil {
		t.Fatalf("replay failed: %v", err)
	}
	if resReplay.Delivery.Status != store.StatusDelivered {
		t.Fatalf("expected DELIVERED after replay, got %s", resReplay.Delivery.Status)
	}
	if len(resReplay.Attempts) != 2 {
		t.Fatalf("expected 2 recorded attempts, got %d", len(resReplay.Attempts))
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(resReplay.Delivery.PayloadJSON), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["email"] != "alex.updated@example.test" {
		t.Fatalf("expected updated payload email, got %v", decoded["email"])
	}
	var origDecoded map[string]any
	if err := json.Unmarshal([]byte(resReplay.Delivery.OriginalPayloadJSON), &origDecoded); err != nil {
		t.Fatal(err)
	}
	if origDecoded["email"] != "alex@example.test" {
		t.Fatalf("expected original payload email to remain preserved, got %v", origDecoded["email"])
	}
}
