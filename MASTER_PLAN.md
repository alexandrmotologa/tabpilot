# `tabpilot`: Architecture, Engineering and Release Master Plan

> Chrome Manifest V3 Side-Panel extraction agent paired with a Go webhook replay gateway and n8n workflow export pack.
> Target positioning: AI Workflow & Browser Automation Engineer, Full-Stack Go & TypeScript Developer, Product Builder.
> Deployment model: Unpacked Chrome Extension MV3 (`extension/`) + standalone Go 1.27 daemon & embedded Replay Console (`backend/`). **Vercel deployment omitted intentionally** (native browser extension + Go binary project; verified live over real local Go server and unpacked Chromium MV3 session).

## 1. Executive Summary and Strategic Positioning

### 1.1 Real-World Business Problem
Knowledge workers in operations, recruiting, sales, and procurement copy data manually every day from live browser tabs (email threads, LinkedIn profiles, supplier portals, SaaS billing tables, issue trackers) into internal CRMs, spreadsheets, or n8n workflows:
1. **Fragile copy-paste and broken schemas:** Copying free-form page text leads to missing fields, broken dates, and manual re-typing across multiple browser tabs.
2. **Blind automation scripts:** Scraping scripts either run brittle CSS selectors without user review or fire webhooks blindly without verifying sensitive fields before mutating CRM/ERP records.
3. **Silent webhook drops:** When a browser extension sends an extraction payload directly to an external webhook or n8n endpoint and the endpoint times out or rate-limits, the user loses the work with no retry queue or payload audit log.

### 1.2 Ecosystem Positioning (0% Overlap)
Positioned against companion repositories with zero functional duplication:
- [browserpilot](https://github.com/alexandrmotologa/browserpilot): Autonomous headless CDP vision-language web agent (`a11y` grounding + human takeover) for multi-step navigation tasks, not a lightweight Chrome MV3 Side Panel capture tool.
- [crawlcraft](https://github.com/alexandrmotologa/crawlcraft): Asynchronous server-side web crawler and markdown synthesizer for RAG pipelines, without interactive extension UI or webhook replay queues.
- [domdrift](https://github.com/alexandrmotologa/domdrift): CDP three-tier self-healing scraper engine in Go for scheduled server-side scraping pipelines, whereas `tabpilot` runs inside the user's active tab on demand.
- [defectflow](https://github.com/alexandrmotologa/defectflow): Captures 60-second rolling bug-triage ring buffers (HAR, console, keyframes) for Jira/GitHub/Linear bug reports, not business entity extraction into CRM/n8n.
- [omnivault](https://github.com/alexandrmotologa/omnivault): Local-first read-it-later PWA with SQLite FTS5 web clipping and margin notes for personal research, with no outbound webhook gateway or schema extraction.
- [formpilot](https://github.com/alexandrmotologa/formpilot): Server-side unstructured text-to-CRM reverse-ETL ingestion engine, without a browser extension content script or DOM quote highlighter.
- [hookrelay](https://github.com/alexandrmotologa/hookrelay) & [idemgate](https://github.com/alexandrmotologa/idemgate): Backend multi-tenant webhook fan-out / reactive Java sidecar infrastructure, not a local desktop companion daemon paired with a Chrome Side Panel.
- [har2flow](https://github.com/alexandrmotologa/har2flow): Converts exported static HAR network recordings into offline API flow graphs.
- [n8n-nodes-guardrails](https://github.com/alexandrmotologa/n8n-nodes-guardrails), [n8n-enterprise-ai-pack](https://github.com/alexandrmotologa/n8n-enterprise-ai-pack), & [n8nflow-guard](https://github.com/alexandrmotologa/n8nflow-guard): Server-side n8n nodes, workflow packs, and static workflow JSON linters, with zero browser-extension DOM capture component.
- `tabpilot` (this project): Lives directly inside the user's active Chromium tab via **Chrome Manifest V3 Side Panel**, extracts structured entities (`CRM_LEAD`, `SUPPORT_ESCALATION`, `VENDOR_QUOTE`, `CANDIDATE_INTAKE`, plus custom fields) anchored to exact DOM element selectors and source text quotes, enforces a 1-click editable human review gate inside the Side Panel, and dispatches deliveries through a **Go 1.27 Idempotent Webhook Replay Daemon** with an embedded local SQLite WAL queue and importable n8n workflow blueprints.

### 1.3 Portfolio, GitHub and LinkedIn Positioning
- GitHub metadata coupling (12 topics across 4 dimensions):
  - Primary Domain: `browser-automation`, `workflow-automation`, `ai-agent`, `revops`
  - Protocols / Formats: `chrome-extension`, `manifest-v3`, `n8n-workflows`, `json-schema`
  - Engineering Patterns: `evidence-grounded-ai`, `idempotent-webhooks`, `human-in-the-loop`
  - Stack / Category: `go`, `typescript`, `sqlite`
- 60-second demo hook: Open a realistic email/CRM/candidate page in Chromium, click the **tabpilot** Side Panel, extract structured JSON anchored to exact highlighted DOM text (zero hallucinated emails/prices), tweak one field in the Side Panel, click **Approve & Dispatch**, observe an intentional simulated 503 failure hit the **Go Replay Dead-Letter Queue**, and watch one-click exponential-backoff replay succeed into the target n8n webhook.

## 2. System Architecture

```
+-----------------------------------------------------------------------+
|             Chrome Extension Manifest V3 (extension/)                 |
|  Content Script (Read-Only DOM Extractor + Exact Quote Highlighting)  |
|  Side Panel UI (Schema Selector, Field Review, Human Approve Gate)    |
|  MV3 Service Worker (Tab Bridge, Auth Token, Dispatch to Go Daemon)   |
+-----------------------------------------------------------------------+
                                   |
                        HTTP POST + HMAC + Idempotency-Key
                                   v
+-----------------------------------------------------------------------+
|          Go 1.27 Webhook Relay & Replay Daemon (backend/)             |
|                                                                       |
|  +-----------------------------+     +-----------------------------+  |
|  | Schema & AI Structurer      |---->| Anti-SSRF & PII Guard       |  |
|  | - Gemini Server / BYOK +    |     | - Blocks private/loopback   |  |
|  |   deterministic DOM rules   |     |   webhook targets unless    |  |
|  | - Verbatim page quote check |     |   explicit dev allowlist    |  |
|  +-----------------------------+     +-----------------------------+  |
|                                                    |                  |
|                                                    v                  |
|  +-----------------------------------------------------------------+  |
|  |    SQLite WAL Outbox, Exponential Backoff & Replay Console      |  |
|  |  - SHA-256 payload idempotency key (no duplicate CRM inserts)   |  |
|  |  - Embedded Web UI on localhost:8787 (Live Queue, Diff, Replay) |  |
|  +-----------------------------------------------------------------+  |
+-------------------------------------|---------------------------------+
                                      |
                                      v
                        n8n / CRM / Slack Webhooks
```

## 3. Domain, Protocol and Reliability Rules

### 3.1 Grounded DOM Extraction & Deterministic Fallback
- Content script captures clean structured DOM chunks (page title, URL, headings, visible form/table text, mailto/tel links, capped at `30,000` chars) without reading `input[type="password"]`, credit card fields, or hidden script tags.
- Supports 4 structured extraction presets + custom field definitions:
  1. `CRM_LEAD`: `fullName`, `roleTitle`, `company`, `email`, `phone`, `sourceUrl`, `intentSummary`
  2. `SUPPORT_ESCALATION`: `customerEmail`, `accountTier`, `severity`, `orderOrTicketId`, `issueSummary`, `requestedAction`
  3. `VENDOR_QUOTE`: `vendorName`, `skuOrService`, `unitPrice`, `currency`, `incotermOrTerms`, `validUntil`
  4. `CANDIDATE_INTAKE`: `candidateName`, `profileUrl`, `skills`, `yearsExperience`, `location`, `notes`
- **Verbatim Anchor Invariant:** Every extracted email, phone number, URL, or currency amount must match a real substring inside the captured DOM snapshot; unverified LLM guesses are cleared and flagged `NEEDS_HUMAN_INPUT` in the Side Panel.

### 3.2 Idempotent Go Dispatch & Exponential Backoff Replay
- Each approved dispatch computes a canonical key `sha256(targetUrl + schemaId + canonicalJson)` (with optional `allowResend` nonce). Duplicate accidental double-clicks within the idempotency window return the prior delivery receipt instead of double-posting to CRM/n8n.
- Outbound delivery attempts record HTTP status, latency (`ms`), and response snippet in SQLite WAL (`deliveries` table).
- Transient failures (`429`, `5xx`, network timeout) enqueue automatically into the **Replay Queue** with capped jittered backoff (`2s`, `8s`, `30s`) plus manual one-click **Replay Now** and **Edit Payload & Replay** in the Go Replay Console.
- Every dispatched request signs `X-TabPilot-Signature: sha256=<hmac>` and `X-TabPilot-Idempotency-Key` so downstream `n8n` workflows verify authenticity immediately.

### 3.3 Security & Browser Permission Minimalism
- Manifest V3 strictly avoids `<all_urls>` broad background scraping where possible: uses `activeTab`, `sidePanel`, `scripting`, and explicit `storage` permissions so extraction runs **only when the user activates the tabpilot panel**.
- Never reads password fields (`type="password"`) or cookies (`chrome.cookies` not requested).
- Go backend validates target webhook URLs against SSRF (loopback/private CIDR blocking, with explicit opt-in flag `--allow-local-n8n` for local testing), caps payload bodies at `256 KB`, enforces per-minute burst caps on LLM calls, and never commits API keys.

### 3.4 Edge Cases, Failure Modes and Operational Invariants
- **Restricted Browser Pages:** Chrome blocks script injection on `chrome://`, `edge://`, `chrome-extension://`, `about:blank`, and Chrome Web Store pages. The Side Panel detects restricted URLs before calling `chrome.scripting.executeScript` and displays an explicit actionable state instead of throwing an unhandled runtime error.
- **Dynamic Tab Switching & Stale Snapshots:** Changing active tabs or navigating updates the Side Panel context indicator. Clicking a quote chip verifies the captured URL matches the active tab before flashing the DOM element, preventing cross-tab selector mismatches.
- **Empty or Unstructured Pages:** When a page contains no matching email, phone, or currency tokens, deterministic extraction leaves those fields empty (`NEEDS_HUMAN_INPUT`) rather than inventing defaults. Users can always enter or edit values inline before approval.
- **SSRF & DNS Rebinding Protection:** Before dialing any webhook URL, the Go HTTP transport resolves the host IP at connection time (`net.Dialer.Control`) and rejects loopback (`127.0.0.0/8`, `::1`), RFC1918 private networks (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), link-local/cloud metadata (`169.254.0.0/16`, `fe80::/10`), carrier-grade NAT (`100.64.0.0/10`), unspecified (`0.0.0.0/8`, `::`), and multicast ranges unless `--allow-local-n8n` explicitly permits loopback targets (`127.0.0.1`, `::1`, `localhost`).
- **CORS & Local Daemon Boundary:** The Go HTTP server only grants CORS access to `chrome-extension://*`, `http://127.0.0.1:*`, and `http://localhost:*` origins, and optionally verifies `Authorization: Bearer <TABPILOT_API_TOKEN>` when configured.
- **SQLite Concurrency & Shutdown:** SQLite opens in `WAL` mode with `busy_timeout=5000` and `SetMaxOpenConns(1)` to avoid `SQLITE_BUSY`. The background exponential-backoff worker drains in-flight requests cleanly on `SIGINT`/`SIGTERM`.
- **Deterministic Test Receiver Modes:** `/api/test-receiver` supports `mode=200`, `mode=503`, `mode=429`, and `mode=fail_once` (fails first attempt with 503, succeeds on subsequent replay) so retry and dead-letter flows are verifiable end-to-end with zero external SaaS accounts.

## 4. Core Workflows, Human Gates and UI Surfaces

1. **Chrome Extension Side Panel (`extension/`):**
   - Clean capture trigger (`Capture Active Tab`), preset schema selector, highlighted source evidence chips (`Click to scroll/flash element in page`), inline editable form fields with validation badges, and explicit **`Approve & Send to Gateway`** button.
   - Works smoothly offline/without LLM keys using deterministic email/phone/DOM-label extraction fallback.
2. **Go Embedded Replay & Audit Console (`http://127.0.0.1:8787/`):**
   - **Visual Identity (Anti-Template Rule):** *Browser Telemetry & Relay Inspector* using warm graphite header (`#18181B`), crisp white surface (`#FFFFFF`), Signal Cobalt (`#2563EB`), Delivery Emerald (`#059669`), and Replay Amber (`#D97706`) with `Inter` + `JetBrains Mono` (`tabular-nums`).
   - Shows live incoming Side Panel dispatches, delivery latency/status pills (`DELIVERED`, `RETRYING`, `DEAD_LETTER`), payload diff inspector, **1-Click Replay**, built-in deterministic **Test Receiver / Failure Injector (`200 OK` vs `503 Simulate`)**, and **Export n8n Webhook Blueprint JSON**.
3. **Exportable n8n Workflow Pack (`n8n/`):**
   - Ready-to-import n8n JSON templates matching all 4 `tabpilot` schemas including HMAC verification node snippets.

## 5. UX, Accessibility and Verification Targets

- **Language:** Clean English-only UI (`EN`) across Chrome Side Panel and Go Embedded Console.
- **No Mockups:** Real Chromium extension loaded via `--load-extension=...` against realistic local HTML test pages (CRM/Email/Quote/Candidate fixtures) and real HTTP calls into the compiled Go daemon and test receiver.
- **Responsive & Accessible:** Side Panel fluid from `320px` to `480px` width (`0` horizontal overflow, `white-space: nowrap; flex-shrink: 0` on action buttons/badges); Go Web Console verified across `320px` to `1920px` + `accesslumens` (`0` Critical/Serious issues).
- **Release Artifact:** Omit Vercel deploy; publish real unpacked extension + Go source on GitHub, and capture real Chrome Side Panel + Go Console screenshots and demo GIF (`docs/images/tabpilot_demo.gif`).

## 6. Directory Structure

```text
tabpilot/
├── extension/
│   ├── manifest.json                        # MV3 config (activeTab, sidePanel, scripting, storage)
│   ├── package.json                         # Vite / TypeScript MV3 bundler + Vitest
│   ├── src/
│   │   ├── background/service-worker.ts     # Tab messaging & Go daemon dispatch
│   │   ├── content/extractor.ts             # Safe DOM chunker + element flash highlighter
│   │   ├── sidepanel/                       # Side Panel UI, schema editor, human approve gate
│   │   └── shared/types.ts
│   └── tests/                               # DOM extractor & schema verification unit tests
├── backend/
│   ├── go.mod                               # Go 1.27 module
│   ├── cmd/tabpilot-daemon/main.go          # CLI flags (--port, --allow-local-n8n, --db)
│   └── internal/
│       ├── ai/                              # Gemini/OpenAI/Anthropic + deterministic DOM fallback
│       ├── relay/                           # Idempotency, HMAC signer, exponential backoff worker
│       ├── security/                        # Anti-SSRF validator, payload bounds, PII filter
│       ├── store/                           # SQLite WAL persistence
│       └── web/                             # Embedded Replay & Audit Console HTML/CSS/JS
├── fixtures/                                # Realistic HTML target pages (CRM, Support, Quote, CV)
├── n8n/                                     # Importable n8n workflow JSONs for all 4 schemas
├── docs/
│   ├── ARCHITECTURE.md
│   ├── SECURITY_PERMISSIONS.md
│   └── images/
├── .env.example
├── LICENSE
├── README.md
└── MASTER_PLAN.md
```

## 7. Implementation and Verification Roadmap

1. **Phase 1: Chrome Extension MV3 Core (`extension/`)**
   - Build safe DOM extractor (zero password/sensitive field capture), quote-to-element highlighter, Side Panel UI with deterministic fallback + human edit/approve gate, and unit tests.
2. **Phase 2: Go 1.27 Replay Daemon & SQLite WAL Store (`backend/`)**
   - Implement HTTP gateway (`/api/extract`, `/api/dispatch`, `/api/replay/:id`, `/api/deliveries`, `/api/test-receiver`), HMAC signing, SHA-256 idempotency, anti-SSRF guard, AI + deterministic extraction, and `go test ./...`.
3. **Phase 3: Embedded Replay Console, Fixtures & n8n Templates (`backend/internal/web/`, `fixtures/`, `n8n/`)**
   - Build clean responsive Replay Console UI + simulated failure/recovery test target + exportable n8n workflow JSONs.
4. **Phase 4: Real Chromium MV3 E2E Verification, Branding, Media & Release**
   - Run `go test ./...`, extension unit tests/build, launch real Chromium with `--load-extension`, run full capture -> 503 failure -> replay flow + responsive & `accesslumens` audit, generate logo/screenshots/demo GIF (`docs/images/tabpilot_demo.gif`), and update README.
