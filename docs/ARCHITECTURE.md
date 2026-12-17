# Architecture

`tabpilot` splits browser capture and outbound webhook delivery into two processes connected over localhost HTTP.

## 1. Chrome Extension (Manifest V3)

Location: `extension/`

- **Content Script (`src/content/extractor.ts`)**: Runs on demand when the user opens the Side Panel and clicks Capture Active Tab. It collects visible text blocks, headings, table cells, form field values, and `mailto:` or `tel:` links up to a 30,000-character limit. Each block records a CSS selector so the Side Panel can scroll to and flash the source element in the active page.
- **Side Panel (`src/sidepanel/`)**: Provides schema selection (`CRM_LEAD`, `SUPPORT_ESCALATION`, `VENDOR_QUOTE`, `CANDIDATE_INTAKE`, or custom fields), runs local deterministic parsing as an immediate baseline or calls the Go daemon `/api/extract` endpoint, displays quote evidence chips, detects active tab changes, validates required fields inline, and requires clicking **Approve & Send to Gateway** before dispatching.
- **Service Worker (`src/background/service-worker.ts`)**: Coordinates `chrome.tabs`, `chrome.scripting`, `chrome.sidePanel`, and network calls to the Go daemon at `http://127.0.0.1:8787`.

## 2. Go Replay Daemon and Embedded Console

Location: `backend/`

- **Extraction & Grounding (`internal/ai/`)**: Uses Gemini, OpenAI, or Anthropic when an API key is configured, and falls back to deterministic regex and label-proximity extraction when offline or unconfigured. A verbatim anchor check clears any extracted email, phone number, URL, or currency amount that does not appear in the captured DOM snapshot and marks it `NEEDS_HUMAN_INPUT`.
- **Security Guard (`internal/security/`)**: Limits request bodies to 256 KB, enforces per-minute rate limits on LLM calls, checks `chrome-extension://` and `127.0.0.1` CORS origins, and blocks SSRF connections to private, loopback, link-local, or cloud metadata IP ranges unless `--allow-local-n8n` is enabled for loopback testing.
- **Outbox & Replay Worker (`internal/relay/`, `internal/store/`)**: Persists deliveries (preserving `original_payload_json`, `payload_json`, and `evidence_json`) and attempt logs in SQLite WAL (`deliveries` and `delivery_attempts` tables). Computes a canonical idempotency key `sha256(targetUrl + schemaId + canonicalJson)` to prevent duplicate inserts on repeated clicks. Signs outbound webhooks with `X-TabPilot-Signature: sha256=<hmac>` and `X-TabPilot-Idempotency-Key`. Automatically retries `429`, `5xx`, and network errors with capped jittered backoff (`2s`, `8s`, `30s`) before moving failed records to `DEAD_LETTER`.
- **Embedded Web Console (`internal/web/`)**: Served at `http://127.0.0.1:8787/` using Go `embed.FS`. Displays live delivery status, persistent payload diffs against original captures, field evidence quotes and selectors, 1-click replay, editable payload replay, optional Bearer token unlock when `TABPILOT_API_TOKEN` is enabled, built-in test receiver mode controls (`200`, `503`, `429`, `fail_once`), and n8n workflow JSON downloads with `crypto.timingSafeEqual` HMAC verification.
