package relay

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/alexandrmotologa/tabpilot/backend/internal/schemas"
	"github.com/alexandrmotologa/tabpilot/backend/internal/security"
	"github.com/alexandrmotologa/tabpilot/backend/internal/store"
	"github.com/google/uuid"
)

var backoffSchedule = []time.Duration{
	2 * time.Second,
	8 * time.Second,
	30 * time.Second,
}

type DispatchRequest struct {
	TargetURL   string                           `json:"targetUrl"`
	SchemaID    schemas.SchemaID                 `json:"schemaId"`
	PageURL     string                           `json:"pageUrl"`
	PageTitle   string                           `json:"pageTitle"`
	Payload     map[string]any                   `json:"payload"`
	Evidence    map[string]schemas.FieldEvidence `json:"evidence,omitempty"`
	AllowResend bool                             `json:"allowResend,omitempty"`
}

type DispatchResult struct {
	Delivery     store.Delivery  `json:"delivery"`
	Attempts     []store.Attempt `json:"attempts"`
	Deduplicated bool            `json:"deduplicated"`
}

type Service struct {
	store      *store.Store
	httpClient *http.Client
	hmacSecret string
	allowLocal bool
	inflight   sync.Map
}

func NewService(st *store.Store, hmacSecret string, allowLocal bool) *Service {
	if strings.TrimSpace(hmacSecret) == "" {
		hmacSecret = "tabpilot-local-dev-secret-change-in-prod"
	}
	return &Service{
		store:      st,
		httpClient: security.NewSafeHTTPClient(allowLocal, 8*time.Second),
		hmacSecret: hmacSecret,
		allowLocal: allowLocal,
	}
}

func (s *Service) HMACSecret() string {
	return s.hmacSecret
}

// ComputeIdempotencyKey computes sha256(targetUrl + "\n" + schemaId + "\n" + canonicalJson).
func ComputeIdempotencyKey(targetURL, schemaID string, canonicalJSON []byte, nonce string) string {
	h := sha256.New()
	h.Write([]byte(strings.TrimSpace(targetURL)))
	h.Write([]byte("\n"))
	h.Write([]byte(strings.TrimSpace(schemaID)))
	h.Write([]byte("\n"))
	h.Write(canonicalJSON)
	if nonce != "" {
		h.Write([]byte("\n"))
		h.Write([]byte(nonce))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SignPayload returns the X-TabPilot-Signature value ("sha256=<hex>").
func SignPayload(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func CanonicalJSON(v any) ([]byte, error) {
	return json.Marshal(v)
}

func (s *Service) Dispatch(ctx context.Context, req DispatchRequest) (DispatchResult, error) {
	if _, err := security.ValidateWebhookURL(req.TargetURL, s.allowLocal); err != nil {
		return DispatchResult{}, err
	}
	if len(req.Payload) == 0 {
		return DispatchResult{}, fmt.Errorf("payload cannot be empty")
	}

	canonical, err := CanonicalJSON(req.Payload)
	if err != nil {
		return DispatchResult{}, fmt.Errorf("marshal payload: %w", err)
	}
	if len(canonical) > security.MaxPayloadBytes {
		return DispatchResult{}, fmt.Errorf("payload exceeds 256 KB limit")
	}

	nonce := ""
	if req.AllowResend {
		nonce = uuid.NewString()
	}
	idemKey := ComputeIdempotencyKey(req.TargetURL, string(req.SchemaID), canonical, nonce)

	evidenceBytes, _ := json.Marshal(req.Evidence)
	newDelivery := store.Delivery{
		ID:                  "del_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		IdempotencyKey:      idemKey,
		SchemaID:            string(req.SchemaID),
		TargetURL:           strings.TrimSpace(req.TargetURL),
		PageURL:             strings.TrimSpace(req.PageURL),
		PageTitle:           strings.TrimSpace(req.PageTitle),
		OriginalPayloadJSON: string(canonical),
		PayloadJSON:         string(canonical),
		EvidenceJSON:        string(evidenceBytes),
		Status:              store.StatusPending,
		MaxAttempts:         4,
	}

	saved, deduplicated, err := s.store.CreateOrGetIdempotent(ctx, newDelivery)
	if err != nil {
		return DispatchResult{}, err
	}
	if deduplicated {
		full, attempts, err := s.store.GetDelivery(ctx, saved.ID)
		if err != nil {
			return DispatchResult{}, err
		}
		return DispatchResult{
			Delivery:     full,
			Attempts:     attempts,
			Deduplicated: true,
		}, nil
	}

	updated, err := s.attemptDelivery(ctx, saved, false)
	if err != nil {
		return DispatchResult{}, err
	}
	full, attempts, err := s.store.GetDelivery(ctx, updated.ID)
	if err != nil {
		return DispatchResult{}, err
	}
	return DispatchResult{
		Delivery:     full,
		Attempts:     attempts,
		Deduplicated: false,
	}, nil
}

// Replay manually re-attempts delivery for id, optionally updating its JSON payload first.
func (s *Service) Replay(ctx context.Context, id string, editedPayload map[string]any) (DispatchResult, error) {
	d, _, err := s.store.GetDelivery(ctx, id)
	if err != nil {
		return DispatchResult{}, err
	}
	if _, err := security.ValidateWebhookURL(d.TargetURL, s.allowLocal); err != nil {
		return DispatchResult{}, err
	}
	if editedPayload != nil {
		canonical, err := CanonicalJSON(editedPayload)
		if err != nil {
			return DispatchResult{}, fmt.Errorf("invalid payload JSON: %w", err)
		}
		if len(canonical) > security.MaxPayloadBytes {
			return DispatchResult{}, fmt.Errorf("payload exceeds 256 KB limit")
		}
		if err := s.store.UpdatePayload(ctx, id, string(canonical)); err != nil {
			return DispatchResult{}, err
		}
		d.PayloadJSON = string(canonical)
	}

	updated, err := s.attemptDelivery(ctx, d, true)
	if err != nil {
		return DispatchResult{}, err
	}
	full, attempts, err := s.store.GetDelivery(ctx, updated.ID)
	if err != nil {
		return DispatchResult{}, err
	}
	return DispatchResult{
		Delivery: full,
		Attempts: attempts,
	}, nil
}

func (s *Service) attemptDelivery(ctx context.Context, d store.Delivery, manual bool) (store.Delivery, error) {
	if _, loaded := s.inflight.LoadOrStore(d.ID, struct{}{}); loaded {
		return d, nil
	}
	defer s.inflight.Delete(d.ID)

	envelope := map[string]any{
		"deliveryId":     d.ID,
		"idempotencyKey": d.IdempotencyKey,
		"schemaId":       d.SchemaID,
		"pageUrl":        d.PageURL,
		"pageTitle":      d.PageTitle,
		"dispatchedAt":   time.Now().UTC().Format(time.RFC3339),
		"data":           json.RawMessage(d.PayloadJSON),
	}
	bodyBytes, err := json.Marshal(envelope)
	if err != nil {
		return d, err
	}

	ts := fmt.Sprintf("%d", time.Now().UTC().Unix())
	sig := SignPayload(s.hmacSecret, ts, bodyBytes)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TargetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return s.finalizeFailure(ctx, d, 0, 0, err.Error(), "", manual)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "tabpilot-daemon/1.0")
	req.Header.Set("X-TabPilot-Signature", sig)
	req.Header.Set("X-TabPilot-Timestamp", ts)
	req.Header.Set("X-TabPilot-Idempotency-Key", d.IdempotencyKey)
	req.Header.Set("X-TabPilot-Delivery-Id", d.ID)

	start := time.Now()
	resp, err := s.httpClient.Do(req)
	latencyMs := time.Since(start).Milliseconds()
	if err != nil {
		return s.finalizeFailure(ctx, d, 0, latencyMs, err.Error(), "", manual)
	}
	defer resp.Body.Close()

	snippetBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	snippet := strings.TrimSpace(string(snippetBytes))

	attemptNo := d.AttemptCount + 1
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return s.store.RecordAttempt(ctx, d.ID, store.Attempt{
			DeliveryID:      d.ID,
			AttemptNo:       attemptNo,
			HTTPStatus:      resp.StatusCode,
			LatencyMs:       latencyMs,
			ResponseSnippet: snippet,
		}, store.StatusDelivered, "")
	}

	errMsg := fmt.Sprintf("HTTP %d", resp.StatusCode)
	return s.finalizeFailure(ctx, d, resp.StatusCode, latencyMs, errMsg, snippet, manual)
}

func (s *Service) finalizeFailure(ctx context.Context, d store.Delivery, statusCode int, latencyMs int64, errMsg, snippet string, manual bool) (store.Delivery, error) {
	attemptNo := d.AttemptCount + 1
	retryable := statusCode == 0 || statusCode == 408 || statusCode == 429 || statusCode >= 500

	nextStatus := store.StatusDeadLetter
	nextRetryAt := ""

	if retryable && attemptNo < d.MaxAttempts {
		nextStatus = store.StatusRetrying
		idx := attemptNo - 1
		if idx >= len(backoffSchedule) {
			idx = len(backoffSchedule) - 1
		}
		base := backoffSchedule[idx]
		jitter := time.Duration(rand.IntN(400)) * time.Millisecond
		nextRetryAt = time.Now().UTC().Add(base + jitter).Format(time.RFC3339Nano)
	} else if manual && !retryable {
		nextStatus = store.StatusDeadLetter
	}

	return s.store.RecordAttempt(ctx, d.ID, store.Attempt{
		DeliveryID:      d.ID,
		AttemptNo:       attemptNo,
		HTTPStatus:      statusCode,
		LatencyMs:       latencyMs,
		ErrorMessage:    errMsg,
		ResponseSnippet: snippet,
	}, nextStatus, nextRetryAt)
}

// StartWorker runs the exponential-backoff retry loop until ctx is cancelled.
func (s *Service) StartWorker(ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			due, err := s.store.ClaimDueRetries(ctx, now, 10)
			if err != nil || len(due) == 0 {
				continue
			}
			for _, d := range due {
				if ctx.Err() != nil {
					return
				}
				_, _ = s.attemptDelivery(ctx, d, false)
			}
		}
	}
}
