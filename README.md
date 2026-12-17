# tabpilot

Chrome Manifest V3 Side Panel extraction agent paired with a Go webhook replay daemon, SQLite WAL outbox, and importable n8n workflow templates.

`tabpilot` captures visible content from the active browser tab on demand, maps fields into structured schemas (`CRM_LEAD`, `SUPPORT_ESCALATION`, `VENDOR_QUOTE`, `CANDIDATE_INTAKE`, or custom fields), anchors extracted values to exact DOM selectors and verbatim text quotes, and routes approved payloads through a local Go gateway with HMAC-SHA256 signing, idempotency keys, and exponential backoff replay.

## Ecosystem Positioning (0% Overlap)

Within the `B:\workgit` repository collection, `tabpilot` occupies a distinct role:

- `browserpilot` runs headless autonomous CDP navigation with vision grounding; `tabpilot` runs interactively inside the user's own Chrome tab via the Manifest V3 Side Panel.
- `crawlcraft` and `domdrift` run server-side crawls and self-healing scheduled scrapers; `tabpilot` captures only when the user opens the Side Panel and triggers extraction.
- `defectflow` records 60-second bug triage ring buffers (HAR, console, keyframes) for Jira or Linear issues; `tabpilot` extracts operational records (leads, escalations, vendor quotes, candidates) into CRMs and n8n workflows.
- `omnivault` stores personal web clippings and margin notes in a local-first PWA; `tabpilot` validates schemas, enforces human approval, and delivers signed webhooks.
- `formpilot` parses raw server-side text into CRM records; `tabpilot` grounds extractions directly against live browser DOM elements with click-to-highlight verification.
- `hookrelay` and `idemgate` provide backend multi-tenant webhook fan-out and reactive Java sidecars; `tabpilot` pairs a desktop Go replay daemon (`127.0.0.1:8787`) directly with a Chrome MV3 extension and n8n blueprints.
- `n8n-nodes-guardrails`, `n8n-enterprise-ai-pack`, `n8nflow-guard`, and `har2flow` operate on server-side n8n nodes, workflow linting, and offline HAR graphs with no browser capture surface.

## Architecture

1. **Chrome Extension MV3 (`extension/`)**: Uses `activeTab`, `sidePanel`, `scripting`, and `storage` permissions only. Skips password fields, hidden inputs, and credit card autocomplete attributes. Highlights source elements in the active tab when inspecting quote chips and requires explicit approval before sending.
2. **Go Replay Daemon (`backend/`)**: Exposes `/api/extract`, `/api/dispatch`, `/api/deliveries`, `/api/replay/{id}`, `/api/test-receiver`, and `/api/n8n/{schema}` on `127.0.0.1:8787`. Supports Gemini, OpenAI, or Anthropic extraction with automatic fallback to deterministic regex and DOM-label extraction when offline or unconfigured.
3. **SQLite WAL Outbox & Replay Console**: Stores deliveries and attempt history in SQLite WAL. Enforces `sha256(targetUrl + schemaId + canonicalJson)` idempotency, signs `X-TabPilot-Signature` headers, retries `429` and `5xx` failures with jittered backoff (`2s`, `8s`, `30s`), and serves an embedded web console at `http://127.0.0.1:8787/`.
4. **n8n Workflow Pack (`n8n/`)**: Ready-to-import JSON workflows for all four built-in schemas, including HMAC-SHA256 verification snippets.

## Quick Start

### 1. Start the Go Replay Daemon

```bash
cd backend
go run ./cmd/tabpilot-daemon --port 8787 --allow-local-n8n --db tabpilot.db
```

Open `http://127.0.0.1:8787/` to access the Replay & Audit Console.

### 2. Build and Load the Chrome Extension

```bash
cd extension
npm install
npm run build
```

1. Open `chrome://extensions/` in Chromium or Chrome.
2. Enable **Developer mode**.
3. Click **Load unpacked** and select `extension/dist`.
4. Open any fixture in `fixtures/` (for example `fixtures/crm_lead.html`) or any live page, open the **tabpilot** Side Panel, click **Capture Active Tab**, review fields, and click **Approve & Send to Gateway**.

## Repository Layout

- `extension/`: Chrome Manifest V3 TypeScript source, Vite build config, and Vitest unit tests.
- `backend/`: Go 1.27 daemon (`cmd/tabpilot-daemon`), AI/deterministic extractor, anti-SSRF guard, SQLite WAL store, replay worker, and embedded Replay Console.
- `fixtures/`: Local HTML test pages for CRM Lead, Support Escalation, Vendor Quote, and Candidate Intake flows.
- `n8n/`: Importable n8n workflow templates for each preset schema.
- `docs/`: Detailed [Architecture](docs/ARCHITECTURE.md) and [Security & Permissions](docs/SECURITY_PERMISSIONS.md) notes.

## License

MIT. See [LICENSE](LICENSE).
