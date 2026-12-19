<p align="center">
  <img src="docs/images/logo.png?raw=true" alt="TabPilot Logo" width="130" style="border-radius: 24px;" />
</p>

<h1 align="center">tabpilot</h1>

<p align="center">
  Chrome Manifest V3 Side Panel extraction agent paired with a Go 1.27 webhook replay daemon, SQLite WAL outbox, and n8n workflow templates.
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27" />
  <img src="https://img.shields.io/badge/Chrome-Manifest%20V3-4285F4?style=flat-square&logo=googlechrome&logoColor=white" alt="Chrome Manifest V3" />
  <img src="https://img.shields.io/badge/TypeScript-5.8-3178C6?style=flat-square&logo=typescript&logoColor=white" alt="TypeScript 5.8" />
  <img src="https://img.shields.io/badge/SQLite-WAL%20Outbox-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite WAL" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-047857?style=flat-square" alt="MIT License" /></a>
</p>

<p align="center">
  <img src="docs/images/tabpilot_demo.gif?raw=true" alt="TabPilot live browser capture, 503 failure queueing, and payload replay demonstration" width="900" />
</p>

`tabpilot` captures visible content from the active browser tab on demand, maps fields into structured schemas (`CRM_LEAD`, `SUPPORT_ESCALATION`, `VENDOR_QUOTE`, `CANDIDATE_INTAKE`, or `CUSTOM`), anchors extracted values to exact DOM selectors and verbatim text quotes, and routes approved payloads through a local Go gateway with HMAC-SHA256 signing, idempotency keys, and exponential backoff replay.

## Ecosystem Positioning (0% Overlap)

`tabpilot` occupies a distinct role relative to companion projects:

- [browserpilot](https://github.com/alexandrmotologa/browserpilot) runs headless autonomous CDP navigation with vision grounding; `tabpilot` runs interactively inside the user's own Chrome tab via the Manifest V3 Side Panel.
- [crawlcraft](https://github.com/alexandrmotologa/crawlcraft) and [domdrift](https://github.com/alexandrmotologa/domdrift) run server-side crawls and self-healing scheduled scrapers; `tabpilot` captures only when the user opens the Side Panel and triggers extraction.
- [defectflow](https://github.com/alexandrmotologa/defectflow) records 60-second bug triage ring buffers (HAR, console, keyframes) for Jira or Linear issues; `tabpilot` extracts operational records (leads, escalations, vendor quotes, candidates) into CRMs and n8n workflows.
- [omnivault](https://github.com/alexandrmotologa/omnivault) stores personal web clippings and margin notes in a local-first PWA; `tabpilot` validates schemas, enforces human approval, and delivers signed webhooks.
- [formpilot](https://github.com/alexandrmotologa/formpilot) parses raw server-side text into CRM records; `tabpilot` grounds extractions directly against live browser DOM elements with click-to-highlight verification.
- [hookrelay](https://github.com/alexandrmotologa/hookrelay) and [idemgate](https://github.com/alexandrmotologa/idemgate) provide backend multi-tenant webhook fan-out and reactive Java sidecars; `tabpilot` pairs a desktop Go replay daemon (`127.0.0.1:8787`) directly with a Chrome MV3 extension and n8n blueprints.
- [n8n-nodes-guardrails](https://github.com/alexandrmotologa/n8n-nodes-guardrails), [n8n-enterprise-ai-pack](https://github.com/alexandrmotologa/n8n-enterprise-ai-pack), [n8nflow-guard](https://github.com/alexandrmotologa/n8nflow-guard), and [har2flow](https://github.com/alexandrmotologa/har2flow) operate on server-side n8n nodes, workflow linting, and offline HAR graphs with no browser capture surface.

## Interface & Live Execution

### Chrome MV3 Side Panel & Human Review Gate
Captures visible DOM chunks (skipping passwords and credit card fields), highlights source quotes directly in the active tab (`Flash DOM`), validates required fields inline, and enforces explicit approval before sending.

<p align="center">
  <img src="docs/images/tabpilot_sidepanel.png?raw=true" alt="TabPilot Chrome Extension Side Panel" width="380" />
</p>

### Go Replay Console & Persistent Payload Diff
Tracks live outbox deliveries (`DELIVERED`, `RETRYING`, `DEAD_LETTER`), preserves `original_payload_json` for line-by-line diffing after operator edits, displays verbatim field quotes and CSS selectors, and supports 1-click replay.

<p align="center">
  <img src="docs/images/tabpilot_console_desktop.png?raw=true" alt="TabPilot Go Replay Console Desktop" width="900" />
</p>

### Built-in Test Receiver & HMAC Verification Log
Deterministic local receiver (`/api/test-receiver`) with `200 OK`, `Fail Once`, `503 Simulate`, and `429 Rate Limit` modes to verify exponential backoff and `X-TabPilot-Signature` HMAC-SHA256 validation end-to-end.

<p align="center">
  <img src="docs/images/tabpilot_receiver_log.png?raw=true" alt="TabPilot Test Receiver HMAC Log" width="900" />
</p>

### Mobile Responsive Replay Console (`375px`)
Adapts the delivery outbox into stacked cards on narrow viewports with zero horizontal overflow.

<p align="center">
  <img src="docs/images/tabpilot_mobile_responsive.png?raw=true" alt="TabPilot Mobile Responsive Console" width="340" />
</p>

## Architecture

1. **Chrome Extension MV3 (`extension/`)**: Uses `activeTab`, `sidePanel`, `scripting`, and `storage` permissions only. Skips password fields, hidden inputs, and credit card autocomplete attributes. Highlights source elements in the active tab when inspecting quote chips, warns on active tab changes, and validates required fields before dispatch.
2. **Go Replay Daemon (`backend/`)**: Exposes `/api/extract`, `/api/dispatch`, `/api/deliveries`, `/api/replay/{id}`, `/api/test-receiver`, and `/api/n8n/{schema}` on `127.0.0.1:8787`. Supports Gemini, OpenAI, or Anthropic extraction with automatic fallback to deterministic regex and DOM-label extraction when offline or unconfigured. Truncates captured text on valid UTF-8 rune boundaries at 30,000 bytes.
3. **SQLite WAL Outbox & Replay Console**: Stores deliveries (`original_payload_json`, `payload_json`, `evidence_json`) and attempt history in SQLite WAL. Enforces `sha256(targetUrl + schemaId + canonicalJson)` idempotency, signs `X-TabPilot-Signature` headers, retries `429` and `5xx` failures with jittered backoff (`2s`, `8s`, `30s`), and serves an embedded web console at `http://127.0.0.1:8787/`.
4. **n8n Workflow Pack (`n8n/`)**: Ready-to-import JSON workflows for all four built-in schemas, including canonical `sortKeys` and `crypto.timingSafeEqual` HMAC-SHA256 verification.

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
- `docs/`: Detailed [Architecture](docs/ARCHITECTURE.md), [Security & Permissions](docs/SECURITY_PERMISSIONS.md), and captured visual assets (`docs/images/`).

## License

MIT. See [LICENSE](LICENSE).
