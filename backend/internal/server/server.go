package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/alexandrmotologa/tabpilot/backend/internal/ai"
	"github.com/alexandrmotologa/tabpilot/backend/internal/n8n"
	"github.com/alexandrmotologa/tabpilot/backend/internal/relay"
	"github.com/alexandrmotologa/tabpilot/backend/internal/schemas"
	"github.com/alexandrmotologa/tabpilot/backend/internal/security"
	"github.com/alexandrmotologa/tabpilot/backend/internal/store"
	"github.com/alexandrmotologa/tabpilot/backend/internal/web"
)

type ReceiverMode string

const (
	Receiver200      ReceiverMode = "200"
	Receiver503      ReceiverMode = "503"
	Receiver429      ReceiverMode = "429"
	ReceiverFailOnce ReceiverMode = "fail_once"
)

type ReceiverLog struct {
	ReceivedAt     string `json:"receivedAt"`
	DeliveryID     string `json:"deliveryId"`
	IdempotencyKey string `json:"idempotencyKey"`
	SchemaID       string `json:"schemaId"`
	HMACValid      bool   `json:"hmacValid"`
	HTTPStatus     int    `json:"httpStatus"`
	Mode           string `json:"mode"`
	BodyPreview    string `json:"bodyPreview"`
}

type Server struct {
	store      *store.Store
	extractor  *ai.Extractor
	relaySvc   *relay.Service
	allowLocal bool
	apiToken   string

	mu            sync.Mutex
	receiverMode  ReceiverMode
	failOnceSeen  map[string]bool
	receiverLogs  []ReceiverLog
	staticHandler http.Handler
}

func New(st *store.Store, ext *ai.Extractor, rel *relay.Service, allowLocal bool, apiToken string) *Server {
	sub, err := fs.Sub(web.Assets, ".")
	var static http.Handler
	if err == nil {
		static = http.FileServer(http.FS(sub))
	} else {
		static = http.NotFoundHandler()
	}

	return &Server{
		store:         st,
		extractor:     ext,
		relaySvc:      rel,
		allowLocal:    allowLocal,
		apiToken:      apiToken,
		receiverMode:  Receiver200,
		failOnceSeen:  make(map[string]bool),
		receiverLogs:  make([]ReceiverLog, 0, 20),
		staticHandler: static,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/schemas", s.handleSchemas)
	mux.HandleFunc("POST /api/extract", s.handleExtract)
	mux.HandleFunc("POST /api/dispatch", s.handleDispatch)
	mux.HandleFunc("GET /api/deliveries", s.handleListDeliveries)
	mux.HandleFunc("GET /api/deliveries/{id}", s.handleGetDelivery)
	mux.HandleFunc("POST /api/replay/{id}", s.handleReplay)
	mux.HandleFunc("GET /api/n8n/{schema}", s.handleN8NExport)
	mux.HandleFunc("GET /api/test-receiver/mode", s.handleGetReceiverMode)
	mux.HandleFunc("POST /api/test-receiver/mode", s.handleSetReceiverMode)
	mux.HandleFunc("POST /api/test-receiver", s.handleTestReceiver)
	mux.Handle("/", s.staticHandler)

	var handler http.Handler = mux
	handler = security.AuthMiddleware(s.apiToken, handler)
	handler = security.CORSMiddleware(handler)
	return handler
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.GetStats(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Lock()
	mode := s.receiverMode
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"allowLocalN8N":  s.allowLocal,
		"receiverMode":   mode,
		"deliveryStats":  stats,
		"timestamp":      time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleSchemas(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"schemas": schemas.AllBuiltinSchemas(),
	})
}

func (s *Server) handleExtract(w http.ResponseWriter, r *http.Request) {
	security.ReadBoundedBody(r.Context(), w, r)
	var req schemas.ExtractRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid extraction JSON payload: "+err.Error())
		return
	}
	if req.SchemaID == "" {
		req.SchemaID = schemas.SchemaCRMLead
	}
	resp, err := s.extractor.Extract(r.Context(), req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDispatch(w http.ResponseWriter, r *http.Request) {
	security.ReadBoundedBody(r.Context(), w, r)
	var req relay.DispatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid dispatch JSON payload: "+err.Error())
		return
	}
	res, err := s.relaySvc.Dispatch(r.Context(), req)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, security.ErrBlockedHost) || errors.Is(err, security.ErrInvalidScheme) {
			status = http.StatusUnprocessableEntity
		}
		writeJSONError(w, status, err.Error())
		return
	}
	code := http.StatusOK
	if res.Delivery.Status == store.StatusRetrying {
		code = http.StatusAccepted
	}
	writeJSON(w, code, res)
}

func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	statusFilter := r.URL.Query().Get("status")
	q := r.URL.Query().Get("q")
	deliveries, stats, err := s.store.ListDeliveries(r.Context(), statusFilter, q, 100)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deliveries": deliveries,
		"stats":      stats,
	})
}

func (s *Server) handleGetDelivery(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, attempts, err := s.store.GetDelivery(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONError(w, http.StatusNotFound, "delivery not found")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"delivery": d,
		"attempts": attempts,
	})
}

func (s *Server) handleReplay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	security.ReadBoundedBody(r.Context(), w, r)

	var body struct {
		Payload map[string]any `json:"payload,omitempty"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "invalid replay JSON body: "+err.Error())
			return
		}
	}

	res, err := s.relaySvc.Replay(r.Context(), id, body.Payload)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONError(w, http.StatusNotFound, "delivery not found")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleN8NExport(w http.ResponseWriter, r *http.Request) {
	rawSchema := strings.ToUpper(strings.TrimSpace(r.PathValue("schema")))
	wf, err := n8n.BuildWorkflow(schemas.SchemaID(rawSchema))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="tabpilot_%s_n8n.json"`, strings.ToLower(rawSchema)))
	}
	writeJSON(w, http.StatusOK, wf)
}

func (s *Server) handleGetReceiverMode(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	mode := s.receiverMode
	logs := append([]ReceiverLog(nil), s.receiverLogs...)
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"mode": mode,
		"logs": logs,
	})
}

func (s *Server) handleSetReceiverMode(w http.ResponseWriter, r *http.Request) {
	security.ReadBoundedBody(r.Context(), w, r)
	var req struct {
		Mode ReceiverMode `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch req.Mode {
	case Receiver200, Receiver503, Receiver429, ReceiverFailOnce:
	default:
		writeJSONError(w, http.StatusBadRequest, "mode must be one of: 200, 503, 429, fail_once")
		return
	}

	s.mu.Lock()
	s.receiverMode = req.Mode
	if req.Mode == ReceiverFailOnce {
		s.failOnceSeen = make(map[string]bool)
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"mode": req.Mode,
	})
}

func (s *Server) handleTestReceiver(w http.ResponseWriter, r *http.Request) {
	security.ReadBoundedBody(r.Context(), w, r)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	sigHeader := r.Header.Get("X-TabPilot-Signature")
	ts := r.Header.Get("X-TabPilot-Timestamp")
	idemKey := r.Header.Get("X-TabPilot-Idempotency-Key")
	deliveryID := r.Header.Get("X-TabPilot-Delivery-Id")

	hmacValid := verifyHMAC(s.relaySvc.HMACSecret(), ts, rawBody, sigHeader)

	var envelope struct {
		SchemaID string `json:"schemaId"`
	}
	_ = json.Unmarshal(rawBody, &envelope)

	s.mu.Lock()
	mode := s.receiverMode
	status := http.StatusOK
	switch mode {
	case Receiver503:
		status = http.StatusServiceUnavailable
	case Receiver429:
		status = http.StatusTooManyRequests
	case ReceiverFailOnce:
		key := deliveryID
		if key == "" {
			key = idemKey
		}
		if !s.failOnceSeen[key] {
			s.failOnceSeen[key] = true
			status = http.StatusServiceUnavailable
		} else {
			status = http.StatusOK
		}
	}

	preview := string(rawBody)
	if len(preview) > 240 {
		preview = preview[:240] + "..."
	}
	s.receiverLogs = append([]ReceiverLog{{
		ReceivedAt:     time.Now().UTC().Format(time.RFC3339),
		DeliveryID:     deliveryID,
		IdempotencyKey: idemKey,
		SchemaID:       envelope.SchemaID,
		HMACValid:      hmacValid,
		HTTPStatus:     status,
		Mode:           string(mode),
		BodyPreview:    preview,
	}}, s.receiverLogs...)
	if len(s.receiverLogs) > 30 {
		s.receiverLogs = s.receiverLogs[:30]
	}
	s.mu.Unlock()

	if status == http.StatusServiceUnavailable {
		writeJSON(w, status, map[string]any{
			"accepted":  false,
			"error":     "simulated upstream 503 service unavailable",
			"hmacValid": hmacValid,
		})
		return
	}
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "2")
		writeJSON(w, status, map[string]any{
			"accepted":  false,
			"error":     "simulated upstream 429 rate limit",
			"hmacValid": hmacValid,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"accepted":       true,
		"hmacValid":      hmacValid,
		"deliveryId":     deliveryID,
		"idempotencyKey": idemKey,
	})
}

func verifyHMAC(secret, ts string, body []byte, sigHeader string) bool {
	if secret == "" || ts == "" || !strings.HasPrefix(sigHeader, "sha256=") {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(body)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(sigHeader))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
