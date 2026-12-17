import type { DOMChunk, DOMSnapshot } from "../shared/types";

const MAX_CAPTURE_CHARS = 30_000;
const FLASH_STYLE_ID = "tabpilot-flash-style";
const FLASH_CLASS = "tabpilot-evidence-flash";

function isSensitiveControl(el: Element): boolean {
  if (el instanceof HTMLInputElement) {
    const t = (el.type || "").toLowerCase();
    if (t === "password" || t === "hidden") return true;
  }
  const auto = (el.getAttribute("autocomplete") || "").toLowerCase();
  if (auto.startsWith("cc-") || auto === "current-password" || auto === "new-password") {
    return true;
  }
  const name = `${el.getAttribute("name") || ""} ${el.id || ""}`.toLowerCase();
  if (name.includes("password") || name.includes("cvv") || name.includes("cvc") || name.includes("cardnumber")) {
    return true;
  }
  return false;
}

function isHidden(el: Element): boolean {
  if (el.closest("[aria-hidden='true'], script, style, noscript, template")) {
    return true;
  }
  if (el instanceof HTMLElement) {
    if (el.hidden) return true;
    const style = window.getComputedStyle(el);
    if (style.display === "none" || style.visibility === "hidden") {
      return true;
    }
  }
  return false;
}

function cssEscape(value: string): string {
  if (typeof CSS !== "undefined" && typeof CSS.escape === "function") {
    return CSS.escape(value);
  }
  return value.replace(/[^a-zA-Z0-9_-]/g, "\\$&");
}

export function buildCssSelector(el: Element): string {
  if (el.id) {
    return `#${cssEscape(el.id)}`;
  }
  const testId = el.getAttribute("data-testid");
  if (testId) {
    return `[data-testid="${cssEscape(testId)}"]`;
  }

  const parts: string[] = [];
  let current: Element | null = el;
  while (current && current.nodeType === Node.ELEMENT_NODE && current.tagName.toLowerCase() !== "html") {
    const tag = current.tagName.toLowerCase();
    if (current.id) {
      parts.unshift(`#${cssEscape(current.id)}`);
      break;
    }
    const parent: Element | null = current.parentElement;
    if (!parent) {
      parts.unshift(tag);
      break;
    }
    const siblings = Array.from(parent.children).filter((s) => s.tagName === current!.tagName);
    if (siblings.length > 1) {
      const idx = siblings.indexOf(current) + 1;
      parts.unshift(`${tag}:nth-of-type(${idx})`);
    } else {
      parts.unshift(tag);
    }
    current = parent;
    if (parts.length >= 5) break;
  }
  return parts.join(" > ");
}

function resolveLabelForControl(el: Element): string {
  const aria = el.getAttribute("aria-label");
  if (aria) return aria.trim();
  if (el.id) {
    const lbl = document.querySelector(`label[for="${cssEscape(el.id)}"]`);
    if (lbl?.textContent) return lbl.textContent.trim();
  }
  const wrapping = el.closest("label");
  if (wrapping?.textContent) return wrapping.textContent.trim();
  return el.getAttribute("name") || el.getAttribute("placeholder") || "";
}

export function captureDomSnapshot(doc: Document = document, loc: Location = window.location): DOMSnapshot {
  const chunks: DOMChunk[] = [];
  const seen = new Set<string>();
  let totalChars = 0;
  let truncated = false;

  const pushChunk = (chunk: Omit<DOMChunk, "index">) => {
    const cleanText = chunk.text.replace(/\s+/g, " ").trim();
    if (!cleanText && !chunk.href) return;
    if (totalChars + cleanText.length > MAX_CAPTURE_CHARS) {
      truncated = true;
      return;
    }
    const sig = `${chunk.selector}::${cleanText}::${chunk.href || ""}`;
    if (seen.has(sig)) return;
    seen.add(sig);

    totalChars += cleanText.length;
    chunks.push({
      index: chunks.length,
      tag: chunk.tag,
      selector: chunk.selector,
      label: chunk.label,
      text: cleanText,
      href: chunk.href,
    });
  };

  // 1. Headings, paragraphs, list items, table rows, definition pairs, links.
  const candidates = doc.querySelectorAll("h1, h2, h3, h4, dt, dd, tr, li, p, blockquote, a[href], [data-field]");
  for (const el of candidates) {
    if (truncated) break;
    if (isHidden(el) || isSensitiveControl(el)) continue;

    // Skip containers that wrap sensitive inputs directly.
    if (el.querySelector("input[type='password'], input[autocomplete^='cc-']")) continue;

    const tag = el.tagName.toLowerCase();
    const selector = buildCssSelector(el);

    if (tag === "tr") {
      const cells = Array.from(el.querySelectorAll("th, td"))
        .map((c) => (c.textContent || "").replace(/\s+/g, " ").trim())
        .filter(Boolean);
      if (cells.length >= 2) {
        pushChunk({
          tag,
          selector,
          label: cells[0],
          text: cells.slice(1).join(" | "),
        });
      }
      continue;
    }

    if (tag === "dt") {
      const dd = el.nextElementSibling;
      if (dd && dd.tagName.toLowerCase() === "dd" && !isHidden(dd)) {
        pushChunk({
          tag: "dl",
          selector: buildCssSelector(dd),
          label: (el.textContent || "").trim(),
          text: (dd.textContent || "").trim(),
        });
      }
      continue;
    }

    const href = el instanceof HTMLAnchorElement ? el.href : undefined;
    const label = el.getAttribute("data-field") || undefined;
    const text = (el.textContent || "").trim();
    if (text.length > 0 || href) {
      pushChunk({ tag, selector, label, text, href });
    }
  }

  // 2. Visible non-sensitive form inputs.
  const inputs = doc.querySelectorAll("input, select, textarea");
  for (const el of inputs) {
    if (truncated) break;
    if (isHidden(el) || isSensitiveControl(el)) continue;
    let val = "";
    if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement) {
      val = (el.value || "").trim();
    }
    if (!val) continue;
    pushChunk({
      tag: el.tagName.toLowerCase(),
      selector: buildCssSelector(el),
      label: resolveLabelForControl(el),
      text: val,
    });
  }

  const rawText = chunks.map((c) => (c.label ? `${c.label}: ${c.text}` : c.text)).join("\n").slice(0, MAX_CAPTURE_CHARS);

  return {
    url: loc.href,
    title: doc.title || "",
    capturedAt: new Date().toISOString(),
    chunks,
    rawText,
    truncated,
  };
}

export function flashSelectorInPage(selector: string): boolean {
  if (!selector) return false;
  const el = document.querySelector(selector);
  if (!el || !(el instanceof HTMLElement)) return false;

  if (!document.getElementById(FLASH_STYLE_ID)) {
    const style = document.createElement("style");
    style.id = FLASH_STYLE_ID;
    style.textContent = `
      .${FLASH_CLASS} {
        outline: 3px solid #2563EB !important;
        outline-offset: 3px !important;
        background-color: rgba(37, 99, 235, 0.12) !important;
        transition: outline 150ms ease, background-color 150ms ease !important;
      }
    `;
    document.head.appendChild(style);
  }

  el.scrollIntoView?.({ behavior: "smooth", block: "center" });
  el.classList.add(FLASH_CLASS);
  window.setTimeout(() => {
    el.classList.remove(FLASH_CLASS);
  }, 2200);
  return true;
}

// Register global listener only once when injected into a real Chrome tab.
if (typeof chrome !== "undefined" && chrome.runtime?.onMessage) {
  const win = window as unknown as { __tabpilotContentLoaded?: boolean };
  if (!win.__tabpilotContentLoaded) {
    win.__tabpilotContentLoaded = true;
    chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
      if (msg?.type === "TABPILOT_CAPTURE_DOM") {
        sendResponse({ ok: true, snapshot: captureDomSnapshot() });
        return true;
      }
      if (msg?.type === "TABPILOT_FLASH_SELECTOR") {
        const flashed = flashSelectorInPage(String(msg.selector || ""));
        sendResponse({ ok: flashed });
        return true;
      }
      return false;
    });
  }
}
