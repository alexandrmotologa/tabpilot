# Security and Browser Permissions

## Chrome Extension Permission Scope

`extension/manifest.json` requests only four permissions:

- `activeTab`: Grants temporary access to the currently active tab only after explicit user interaction with the extension.
- `sidePanel`: Renders the `tabpilot` review interface beside the page.
- `scripting`: Injects the read-only extractor and element flash helper into the active tab on click.
- `storage`: Saves the daemon URL, target webhook URL, custom field definitions, and optional bearer token in `chrome.storage.local`.

`tabpilot` does not request `<all_urls>`, `cookies`, `history`, `webRequest`, or `tabs` background monitoring.

## DOM Capture Exclusions

During capture, `src/content/extractor.ts` explicitly skips:

- `input[type="password"]` and `input[type="hidden"]`
- Credit card and sensitive autocomplete attributes (`autocomplete^="cc-"`, `autocomplete="current-password"`, `autocomplete="new-password"`)
- `<script>`, `<style>`, `<noscript>`, `<template>`, and `aria-hidden="true"` subtrees
- Elements styled with `display: none` or `visibility: hidden`

Restricted browser surfaces (`chrome://`, `edge://`, `chrome-extension://`, `about:blank`, and Chrome Web Store URLs) are detected before script injection and reported cleanly in the Side Panel.

## Go Daemon Network Controls

- **Anti-SSRF Dialer Control**: Resolves target IP addresses inside `net.Dialer.Control` immediately before establishing a TCP connection, blocking DNS rebinding, loopback (`127.0.0.0/8`, `::1`), RFC1918 private networks (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), link-local metadata endpoints (`169.254.0.0/16`, `fe80::/10`), carrier-grade NAT (`100.64.0.0/10`), and unspecified addresses (`0.0.0.0/8`). Passing `--allow-local-n8n` permits loopback targets (`127.0.0.1`, `::1`, `localhost`) for local n8n instances and the built-in test receiver while keeping RFC1918 and cloud metadata IPs blocked.
- **Webhook Signing**: Every outbound delivery includes `X-TabPilot-Signature: sha256=<hex>` computed with HMAC-SHA256 over `<timestamp>.<bodyBytes>`, alongside `X-TabPilot-Timestamp` and `X-TabPilot-Idempotency-Key`.
- **Payload Caps & Rate Limiting**: Request bodies are capped at 256 KB. LLM extraction routes enforce a configurable per-minute token bucket (`--llm-rpm`).
