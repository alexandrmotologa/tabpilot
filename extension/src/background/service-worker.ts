import { extractDeterministicLocal } from "../shared/fallbackExtractor";
import {
  DEFAULT_SETTINGS,
  isRestrictedTabUrl,
  type DOMSnapshot,
  type ExtensionSettings,
  type FieldSpec,
  type SchemaID,
} from "../shared/types";

chrome.runtime.onInstalled.addListener(() => {
  if (chrome.sidePanel?.setPanelBehavior) {
    chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(() => {});
  }
});

async function getSettings(): Promise<ExtensionSettings> {
  const stored = await chrome.storage.local.get({ ...DEFAULT_SETTINGS } as Record<string, unknown>);
  return {
    daemonUrl: String(stored.daemonUrl || DEFAULT_SETTINGS.daemonUrl).replace(/\/+$/, ""),
    targetUrl: String(stored.targetUrl || DEFAULT_SETTINGS.targetUrl),
    apiToken: String(stored.apiToken || ""),
    customFields: Array.isArray(stored.customFields) ? stored.customFields : DEFAULT_SETTINGS.customFields,
  };
}

function buildAuthHeaders(token: string): Record<string, string> {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  if (token.trim()) {
    headers["Authorization"] = `Bearer ${token.trim()}`;
  }
  return headers;
}

async function resolveTargetTab(): Promise<chrome.tabs.Tab | undefined> {
  const tabs = await chrome.tabs.query({ active: true, currentWindow: true });
  const active = tabs[0];
  const ownPanelPrefix = `chrome-extension://${chrome.runtime.id}/sidepanel.html`;
  if (active?.url?.startsWith(ownPanelPrefix)) {
    const winTabs = await chrome.tabs.query({ currentWindow: true });
    const candidates = winTabs
      .filter((t) => t.id !== active.id && !t.url?.startsWith(ownPanelPrefix) && !isRestrictedTabUrl(t.url))
      .sort((a, b) => (b.lastAccessed ?? 0) - (a.lastAccessed ?? 0));
    if (candidates[0]) {
      return candidates[0];
    }
  }
  return active;
}

async function getActiveTab(): Promise<chrome.tabs.Tab> {
  const tab = await resolveTargetTab();
  if (!tab || typeof tab.id !== "number") {
    throw new Error("No active browser tab found.");
  }
  if (isRestrictedTabUrl(tab.url)) {
    throw new Error("Chrome blocks capture on internal browser pages (chrome://, about:, or Chrome Web Store). Open a regular web page or local fixture.");
  }
  return tab;
}

async function ensureContentScript(tabId: number): Promise<void> {
  try {
    await chrome.scripting.executeScript({
      target: { tabId },
      files: ["content.js"],
    });
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    throw new Error(`Unable to attach extractor to active tab: ${msg}`);
  }
}

chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  (async () => {
    switch (msg?.type) {
      case "GET_ACTIVE_TAB_META": {
        const tab = await resolveTargetTab();
        sendResponse({
          ok: true,
          url: tab?.url || "",
          title: tab?.title || "",
          restricted: isRestrictedTabUrl(tab?.url),
        });
        return;
      }

      case "CAPTURE_ACTIVE_TAB": {
        const tab = await getActiveTab();
        await ensureContentScript(tab.id!);
        const res = await chrome.tabs.sendMessage(tab.id!, { type: "TABPILOT_CAPTURE_DOM" });
        sendResponse(res);
        return;
      }

      case "FLASH_SELECTOR": {
        const tab = await getActiveTab();
        if (msg.expectedUrl && tab.url !== msg.expectedUrl) {
          throw new Error("Active tab URL changed since capture. Re-capture to highlight elements on this page.");
        }
        await ensureContentScript(tab.id!);
        const res = await chrome.tabs.sendMessage(tab.id!, {
          type: "TABPILOT_FLASH_SELECTOR",
          selector: msg.selector,
        });
        sendResponse(res);
        return;
      }

      case "CHECK_DAEMON_HEALTH": {
        const settings = await getSettings();
        const res = await fetch(`${settings.daemonUrl}/api/health`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        sendResponse({ ok: true, health: data });
        return;
      }

      case "EXTRACT_SNAPSHOT": {
        const settings = await getSettings();
        const schemaId = msg.schemaId as SchemaID;
        const customFields = (msg.customFields || settings.customFields) as FieldSpec[];
        const snapshot = msg.snapshot as DOMSnapshot;

        try {
          const res = await fetch(`${settings.daemonUrl}/api/extract`, {
            method: "POST",
            headers: buildAuthHeaders(settings.apiToken),
            body: JSON.stringify({ schemaId, customFields, snapshot }),
          });
          const data = await res.json();
          if (!res.ok) {
            throw new Error(data.error || `HTTP ${res.status}`);
          }
          sendResponse({ ok: true, result: data, daemonOnline: true });
        } catch {
          const local = extractDeterministicLocal(schemaId, customFields, snapshot);
          local.warnings = [
            "Go daemon unreachable; extracted fields locally using deterministic DOM rules.",
          ];
          sendResponse({ ok: true, result: local, daemonOnline: false });
        }
        return;
      }

      case "DISPATCH_PAYLOAD": {
        const settings = await getSettings();
        const res = await fetch(`${settings.daemonUrl}/api/dispatch`, {
          method: "POST",
          headers: buildAuthHeaders(settings.apiToken),
          body: JSON.stringify(msg.payload),
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok && res.status !== 202) {
          throw new Error(data.error || `Dispatch failed with HTTP ${res.status}`);
        }
        sendResponse({ ok: true, result: data });
        return;
      }

      default:
        sendResponse({ ok: false, error: `Unknown message type: ${String(msg?.type)}` });
    }
  })().catch((err) => {
    sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) });
  });

  return true;
});
