package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Status string

const (
	StatusPending    Status = "PENDING"
	StatusRetrying   Status = "RETRYING"
	StatusDelivered  Status = "DELIVERED"
	StatusDeadLetter Status = "DEAD_LETTER"
)

type Delivery struct {
	ID                  string `json:"id"`
	IdempotencyKey      string `json:"idempotencyKey"`
	SchemaID            string `json:"schemaId"`
	TargetURL           string `json:"targetUrl"`
	PageURL             string `json:"pageUrl"`
	PageTitle           string `json:"pageTitle"`
	OriginalPayloadJSON string `json:"originalPayloadJson"`
	PayloadJSON         string `json:"payloadJson"`
	EvidenceJSON        string `json:"evidenceJson"`
	Status              Status `json:"status"`
	AttemptCount        int    `json:"attemptCount"`
	MaxAttempts         int    `json:"maxAttempts"`
	LastHTTPStatus      int    `json:"lastHttpStatus"`
	LastLatencyMs       int64  `json:"lastLatencyMs"`
	LastError           string `json:"lastError"`
	LastResponseSnippet string `json:"lastResponseSnippet"`
	NextRetryAt         string `json:"nextRetryAt,omitempty"`
	CreatedAt           string `json:"createdAt"`
	UpdatedAt           string `json:"updatedAt"`
	DeliveredAt         string `json:"deliveredAt,omitempty"`
}

type Attempt struct {
	ID              int64  `json:"id"`
	DeliveryID      string `json:"deliveryId"`
	AttemptNo       int    `json:"attemptNo"`
	HTTPStatus      int    `json:"httpStatus"`
	LatencyMs       int64  `json:"latencyMs"`
	ErrorMessage    string `json:"errorMessage,omitempty"`
	ResponseSnippet string `json:"responseSnippet,omitempty"`
	CreatedAt       string `json:"createdAt"`
}

type Stats struct {
	Total      int `json:"total"`
	Delivered  int `json:"delivered"`
	Retrying   int `json:"retrying"`
	DeadLetter int `json:"deadLetter"`
	Pending    int `json:"pending"`
}

type Store struct {
	db *sql.DB
}

func Open(dbPath string) (*Store, error) {
	if strings.TrimSpace(dbPath) == "" {
		dbPath = "tabpilot.db"
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA foreign_keys=ON;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite pragma %q: %w", p, err)
		}
	}

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	const ddl = `
CREATE TABLE IF NOT EXISTS deliveries (
	id TEXT PRIMARY KEY,
	idempotency_key TEXT NOT NULL UNIQUE,
	schema_id TEXT NOT NULL,
	target_url TEXT NOT NULL,
	page_url TEXT NOT NULL DEFAULT '',
	page_title TEXT NOT NULL DEFAULT '',
	original_payload_json TEXT NOT NULL DEFAULT '',
	payload_json TEXT NOT NULL,
	evidence_json TEXT NOT NULL DEFAULT '{}',
	status TEXT NOT NULL,
	attempt_count INTEGER NOT NULL DEFAULT 0,
	max_attempts INTEGER NOT NULL DEFAULT 4,
	last_http_status INTEGER NOT NULL DEFAULT 0,
	last_latency_ms INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	last_response_snippet TEXT NOT NULL DEFAULT '',
	next_retry_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	delivered_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_deliveries_status_retry ON deliveries(status, next_retry_at);
CREATE INDEX IF NOT EXISTS idx_deliveries_created_at ON deliveries(created_at DESC);

CREATE TABLE IF NOT EXISTS delivery_attempts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	delivery_id TEXT NOT NULL REFERENCES deliveries(id) ON DELETE CASCADE,
	attempt_no INTEGER NOT NULL,
	http_status INTEGER NOT NULL DEFAULT 0,
	latency_ms INTEGER NOT NULL DEFAULT 0,
	error_message TEXT NOT NULL DEFAULT '',
	response_snippet TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attempts_delivery_id ON delivery_attempts(delivery_id, attempt_no);
`
	if _, err := s.db.Exec(ddl); err != nil {
		return err
	}
	return s.ensureColumn("deliveries", "original_payload_json", "TEXT NOT NULL DEFAULT ''")
}

func (s *Store) ensureColumn(table, column, definition string) error {
	rows, err := s.db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, definition))
	return err
}

// CreateOrGetIdempotent inserts a new delivery or returns the existing row if
// the same idempotencyKey already exists.
func (s *Store) CreateOrGetIdempotent(ctx context.Context, d Delivery) (Delivery, bool, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if d.CreatedAt == "" {
		d.CreatedAt = now
	}
	d.UpdatedAt = now
	if d.MaxAttempts <= 0 {
		d.MaxAttempts = 4
	}
	if d.Status == "" {
		d.Status = StatusPending
	}
	if d.EvidenceJSON == "" {
		d.EvidenceJSON = "{}"
	}
	if d.OriginalPayloadJSON == "" {
		d.OriginalPayloadJSON = d.PayloadJSON
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO deliveries (
			id, idempotency_key, schema_id, target_url, page_url, page_title,
			original_payload_json, payload_json, evidence_json, status, attempt_count, max_attempts,
			last_http_status, last_latency_ms, last_error, last_response_snippet,
			next_retry_at, created_at, updated_at, delivered_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(idempotency_key) DO NOTHING
	`,
		d.ID, d.IdempotencyKey, d.SchemaID, d.TargetURL, d.PageURL, d.PageTitle,
		d.OriginalPayloadJSON, d.PayloadJSON, d.EvidenceJSON, string(d.Status), d.AttemptCount, d.MaxAttempts,
		d.LastHTTPStatus, d.LastLatencyMs, d.LastError, d.LastResponseSnippet,
		d.NextRetryAt, d.CreatedAt, d.UpdatedAt, d.DeliveredAt,
	)
	if err != nil {
		return Delivery{}, false, err
	}

	existing, err := s.GetByIdempotencyKey(ctx, d.IdempotencyKey)
	if err != nil {
		return Delivery{}, false, err
	}
	deduplicated := existing.ID != d.ID
	return existing, deduplicated, nil
}

func (s *Store) GetByIdempotencyKey(ctx context.Context, key string) (Delivery, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, idempotency_key, schema_id, target_url, page_url, page_title,
		       original_payload_json, payload_json, evidence_json, status, attempt_count, max_attempts,
		       last_http_status, last_latency_ms, last_error, last_response_snippet,
		       next_retry_at, created_at, updated_at, delivered_at
		FROM deliveries WHERE idempotency_key = ?
	`, key)
	return scanDelivery(row)
}

func (s *Store) GetDelivery(ctx context.Context, id string) (Delivery, []Attempt, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, idempotency_key, schema_id, target_url, page_url, page_title,
		       original_payload_json, payload_json, evidence_json, status, attempt_count, max_attempts,
		       last_http_status, last_latency_ms, last_error, last_response_snippet,
		       next_retry_at, created_at, updated_at, delivered_at
		FROM deliveries WHERE id = ?
	`, id)
	d, err := scanDelivery(row)
	if err != nil {
		return Delivery{}, nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, delivery_id, attempt_no, http_status, latency_ms, error_message, response_snippet, created_at
		FROM delivery_attempts WHERE delivery_id = ? ORDER BY attempt_no ASC
	`, id)
	if err != nil {
		return d, nil, err
	}
	defer rows.Close()

	attempts := make([]Attempt, 0)
	for rows.Next() {
		var a Attempt
		if err := rows.Scan(&a.ID, &a.DeliveryID, &a.AttemptNo, &a.HTTPStatus, &a.LatencyMs, &a.ErrorMessage, &a.ResponseSnippet, &a.CreatedAt); err != nil {
			return d, nil, err
		}
		attempts = append(attempts, a)
	}
	return d, attempts, rows.Err()
}

func (s *Store) ListDeliveries(ctx context.Context, statusFilter, query string, limit int) ([]Delivery, Stats, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	var clauses []string
	var args []any
	if sf := strings.TrimSpace(statusFilter); sf != "" && sf != "ALL" {
		clauses = append(clauses, "status = ?")
		args = append(args, sf)
	}
	if q := strings.TrimSpace(query); q != "" {
		clauses = append(clauses, "(schema_id LIKE ? OR target_url LIKE ? OR page_title LIKE ? OR payload_json LIKE ? OR idempotency_key LIKE ?)")
		pat := "%" + q + "%"
		args = append(args, pat, pat, pat, pat, pat)
	}

	sqlStr := `
		SELECT id, idempotency_key, schema_id, target_url, page_url, page_title,
		       original_payload_json, payload_json, evidence_json, status, attempt_count, max_attempts,
		       last_http_status, last_latency_ms, last_error, last_response_snippet,
		       next_retry_at, created_at, updated_at, delivered_at
		FROM deliveries`
	if len(clauses) > 0 {
		sqlStr += " WHERE " + strings.Join(clauses, " AND ")
	}
	sqlStr += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return nil, Stats{}, err
	}
	defer rows.Close()

	list := make([]Delivery, 0)
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, Stats{}, err
		}
		list = append(list, d)
	}
	if err := rows.Err(); err != nil {
		return nil, Stats{}, err
	}

	stats, err := s.GetStats(ctx)
	return list, stats, err
}

func (s *Store) GetStats(ctx context.Context) (Stats, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT status, COUNT(*) FROM deliveries GROUP BY status`)
	if err != nil {
		return Stats{}, err
	}
	defer rows.Close()

	var st Stats
	for rows.Next() {
		var status string
		var cnt int
		if err := rows.Scan(&status, &cnt); err != nil {
			return st, err
		}
		st.Total += cnt
		switch Status(status) {
		case StatusDelivered:
			st.Delivered += cnt
		case StatusRetrying:
			st.Retrying += cnt
		case StatusDeadLetter:
			st.DeadLetter += cnt
		case StatusPending:
			st.Pending += cnt
		}
	}
	return st, rows.Err()
}

func (s *Store) RecordAttempt(ctx context.Context, deliveryID string, attempt Attempt, nextStatus Status, nextRetryAt string) (Delivery, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if attempt.CreatedAt == "" {
		attempt.CreatedAt = now
	}
	deliveredAt := ""
	if nextStatus == StatusDelivered {
		deliveredAt = now
		nextRetryAt = ""
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Delivery{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO delivery_attempts (delivery_id, attempt_no, http_status, latency_ms, error_message, response_snippet, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, deliveryID, attempt.AttemptNo, attempt.HTTPStatus, attempt.LatencyMs, attempt.ErrorMessage, attempt.ResponseSnippet, attempt.CreatedAt); err != nil {
		return Delivery{}, err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE deliveries
		SET status = ?,
		    attempt_count = ?,
		    last_http_status = ?,
		    last_latency_ms = ?,
		    last_error = ?,
		    last_response_snippet = ?,
		    next_retry_at = ?,
		    updated_at = ?,
		    delivered_at = CASE WHEN ? != '' THEN ? ELSE delivered_at END
		WHERE id = ?
	`, string(nextStatus), attempt.AttemptNo, attempt.HTTPStatus, attempt.LatencyMs, attempt.ErrorMessage, attempt.ResponseSnippet, nextRetryAt, now, deliveredAt, deliveredAt, deliveryID); err != nil {
		return Delivery{}, err
	}

	if err := tx.Commit(); err != nil {
		return Delivery{}, err
	}
	d, _, err := s.GetDelivery(ctx, deliveryID)
	return d, err
}

func (s *Store) ClaimDueRetries(ctx context.Context, now time.Time, limit int) ([]Delivery, error) {
	if limit <= 0 {
		limit = 10
	}
	cutoff := now.UTC().Format(time.RFC3339Nano)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, idempotency_key, schema_id, target_url, page_url, page_title,
		       original_payload_json, payload_json, evidence_json, status, attempt_count, max_attempts,
		       last_http_status, last_latency_ms, last_error, last_response_snippet,
		       next_retry_at, created_at, updated_at, delivered_at
		FROM deliveries
		WHERE status = ? AND next_retry_at != '' AND next_retry_at <= ?
		ORDER BY next_retry_at ASC
		LIMIT ?
	`, string(StatusRetrying), cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Delivery
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

func (s *Store) UpdatePayload(ctx context.Context, id, payloadJSON string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
		UPDATE deliveries SET payload_json = ?, updated_at = ? WHERE id = ?
	`, payloadJSON, now, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanDelivery(sc scanner) (Delivery, error) {
	var d Delivery
	var status string
	err := sc.Scan(
		&d.ID, &d.IdempotencyKey, &d.SchemaID, &d.TargetURL, &d.PageURL, &d.PageTitle,
		&d.OriginalPayloadJSON, &d.PayloadJSON, &d.EvidenceJSON, &status, &d.AttemptCount, &d.MaxAttempts,
		&d.LastHTTPStatus, &d.LastLatencyMs, &d.LastError, &d.LastResponseSnippet,
		&d.NextRetryAt, &d.CreatedAt, &d.UpdatedAt, &d.DeliveredAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Delivery{}, sql.ErrNoRows
	}
	if d.OriginalPayloadJSON == "" {
		d.OriginalPayloadJSON = d.PayloadJSON
	}
	d.Status = Status(status)
	return d, err
}
