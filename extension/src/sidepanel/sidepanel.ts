import {
  BUILTIN_SCHEMAS,
  DEFAULT_SETTINGS,
  type DOMSnapshot,
  type DispatchResult,
  type ExtensionSettings,
  type ExtractResponse,
  type FieldKind,
  type FieldSpec,
  type SchemaID,
} from "../shared/types";
import { resolveSchemaDef, validateRequiredFields } from "../shared/fallbackExtractor";

interface PanelState {
  settings: ExtensionSettings;
  schemaId: SchemaID;
  snapshot: DOMSnapshot | null;
  extraction: ExtractResponse | null;
  editedFields: Record<string, string>;
}

const state: PanelState = {
  settings: { ...DEFAULT_SETTINGS },
  schemaId: "CRM_LEAD",
  snapshot: null,
  extraction: null,
  editedFields: {},
};

const els = {
  daemonStatusPill: document.getElementById("daemonStatusPill")!,
  toggleSettingsBtn: document.getElementById("toggleSettingsBtn") as HTMLButtonElement,
  settingsDrawer: document.getElementById("settingsDrawer")!,
  daemonUrlInput: document.getElementById("daemonUrlInput") as HTMLInputElement,
  targetUrlInput: document.getElementById("targetUrlInput") as HTMLInputElement,
  apiTokenInput: document.getElementById("apiTokenInput") as HTMLInputElement,
  openConsoleLink: document.getElementById("openConsoleLink") as HTMLAnchorElement,
  saveSettingsBtn: document.getElementById("saveSettingsBtn") as HTMLButtonElement,
  tabTitle: document.getElementById("tabTitle")!,
  tabUrl: document.getElementById("tabUrl")!,
  schemaSelect: document.getElementById("schemaSelect") as HTMLSelectElement,
  captureBtn: document.getElementById("captureBtn") as HTMLButtonElement,
  customFieldsCard: document.getElementById("customFieldsCard")!,
  addCustomFieldBtn: document.getElementById("addCustomFieldBtn") as HTMLButtonElement,
  customFieldsList: document.getElementById("customFieldsList")!,
  statusNotice: document.getElementById("statusNotice")!,
  reviewCard: document.getElementById("reviewCard")!,
  extractModeBadge: document.getElementById("extractModeBadge")!,
  fieldsContainer: document.getElementById("fieldsContainer")!,
  allowResendChk: document.getElementById("allowResendChk") as HTMLInputElement,
  approveDispatchBtn: document.getElementById("approveDispatchBtn") as HTMLButtonElement,
  receiptCard: document.getElementById("receiptCard")!,
  receiptStatusBadge: document.getElementById("receiptStatusBadge")!,
  receiptDeliveryId: document.getElementById("receiptDeliveryId")!,
  receiptLatency: document.getElementById("receiptLatency")!,
  receiptIdemKey: document.getElementById("receiptIdemKey")!,
  receiptConsoleLink: document.getElementById("receiptConsoleLink") as HTMLAnchorElement,
};

function showNotice(text: string, kind: "error" | "warning" | "success" = "warning") {
  els.statusNotice.textContent = text;
  els.statusNotice.className = `notice is-${kind}`;
  els.statusNotice.hidden = false;
}

function clearNotice() {
  els.statusNotice.hidden = true;
}

async function sendMessage<T>(payload: Record<string, unknown>): Promise<T> {
  const response = await chrome.runtime.sendMessage(payload);
  if (!response?.ok) {
    throw new Error(response?.error || "Extension messaging failed");
  }
  return response as T;
}

async function loadSettings() {
  const stored = await chrome.storage.local.get({ ...DEFAULT_SETTINGS } as Record<string, unknown>);
  state.settings = {
    daemonUrl: String(stored.daemonUrl || DEFAULT_SETTINGS.daemonUrl).replace(/\/+$/, ""),
    targetUrl: String(stored.targetUrl || DEFAULT_SETTINGS.targetUrl),
    apiToken: String(stored.apiToken || ""),
    customFields: Array.isArray(stored.customFields)
      ? (stored.customFields as FieldSpec[])
      : DEFAULT_SETTINGS.customFields,
  };
  els.daemonUrlInput.value = state.settings.daemonUrl;
  els.targetUrlInput.value = state.settings.targetUrl;
  els.apiTokenInput.value = state.settings.apiToken;
  els.openConsoleLink.href = `${state.settings.daemonUrl}/`;
  els.receiptConsoleLink.href = `${state.settings.daemonUrl}/`;
}

async function refreshHealth() {
  try {
    await sendMessage({ type: "CHECK_DAEMON_HEALTH" });
    els.daemonStatusPill.textContent = "Daemon Online";
    els.daemonStatusPill.className = "daemon-pill is-online";
  } catch {
    els.daemonStatusPill.textContent = "Offline Fallback";
    els.daemonStatusPill.className = "daemon-pill is-offline";
  }
}

async function refreshActiveTabMeta() {
  try {
    const meta = await sendMessage<{ url: string; title: string; restricted: boolean }>({
      type: "GET_ACTIVE_TAB_META",
    });
    els.tabTitle.textContent = meta.title || "Active Tab";
    els.tabUrl.textContent = meta.url || "No URL";

    if (meta.restricted) {
      showNotice("Internal browser tab detected. Switch to a regular page or fixture to capture.", "warning");
      return;
    }
    if (state.snapshot && meta.url && meta.url !== state.snapshot.url) {
      showNotice("Active tab changed since capture. Click Capture Active Tab to refresh extracted fields.", "warning");
    }
  } catch {
    // Ignore when no active window
  }
}

function renderCustomFields() {
  els.customFieldsCard.hidden = state.schemaId !== "CUSTOM";
  if (state.schemaId !== "CUSTOM") return;

  els.customFieldsList.innerHTML = "";
  state.settings.customFields.forEach((field, idx) => {
    const row = document.createElement("div");
    row.className = "custom-field-row";

    const keyInput = document.createElement("input");
    keyInput.type = "text";
    keyInput.className = "text-input mono";
    keyInput.value = field.key;
    keyInput.placeholder = "fieldKey";
    keyInput.setAttribute("aria-label", `Custom field key ${idx + 1}`);
    keyInput.addEventListener("change", async () => {
      const cleaned = keyInput.value.trim();
      if (!cleaned) return;
      state.settings.customFields[idx].key = cleaned;
      state.settings.customFields[idx].label = cleaned;
      await chrome.storage.local.set({ customFields: state.settings.customFields });
      if (state.snapshot) await runExtraction();
    });

    const kindSelect = document.createElement("select");
    kindSelect.className = "select-input";
    kindSelect.setAttribute("aria-label", `Custom field type ${idx + 1}`);
    (["text", "email", "phone", "url", "currency"] as FieldKind[]).forEach((k) => {
      const opt = document.createElement("option");
      opt.value = k;
      opt.textContent = k;
      opt.selected = field.kind === k;
      kindSelect.appendChild(opt);
    });
    kindSelect.addEventListener("change", async () => {
      const nextKind = kindSelect.value as FieldKind;
      state.settings.customFields[idx].kind = nextKind;
      state.settings.customFields[idx].verbatim =
        nextKind === "email" || nextKind === "phone" || nextKind === "url" || nextKind === "currency";
      await chrome.storage.local.set({ customFields: state.settings.customFields });
      if (state.snapshot) await runExtraction();
    });

    const removeBtn = document.createElement("button");
    removeBtn.type = "button";
    removeBtn.className = "btn-secondary";
    removeBtn.textContent = "Remove";
    removeBtn.addEventListener("click", async () => {
      state.settings.customFields.splice(idx, 1);
      await chrome.storage.local.set({ customFields: state.settings.customFields });
      renderCustomFields();
      if (state.snapshot) await runExtraction();
    });

    row.append(keyInput, kindSelect, removeBtn);
    els.customFieldsList.appendChild(row);
  });
}

function renderExtraction() {
  if (!state.extraction) {
    els.reviewCard.hidden = true;
    return;
  }

  els.reviewCard.hidden = false;
  els.extractModeBadge.textContent = state.extraction.provider
    ? `${state.extraction.mode} (${state.extraction.provider})`
    : state.extraction.mode;

  const def = resolveSchemaDef(state.schemaId, state.settings.customFields);
  els.fieldsContainer.innerHTML = "";

  for (const spec of def.fields) {
    const val = state.editedFields[spec.key] ?? state.extraction.fields[spec.key] ?? "";
    const ev = state.extraction.evidence[spec.key];
    const status = ev?.status || (val ? "VERIFIED" : spec.required ? "NEEDS_HUMAN_INPUT" : "EMPTY");

    const card = document.createElement("div");
    card.className = `field-card ${status === "NEEDS_HUMAN_INPUT" && !val ? "needs-input" : ""}`;
    card.dataset.fieldKey = spec.key;

    const labelRow = document.createElement("div");
    labelRow.className = "field-label-row";

    const label = document.createElement("label");
    const inputId = `field_${spec.key}`;
    label.htmlFor = inputId;
    label.textContent = spec.required ? `${spec.label} *` : spec.label;

    const badge = document.createElement("span");
    badge.className = `status-badge badge-${status}`;
    badge.textContent = status;
    labelRow.append(label, badge);

    const isLong = spec.key.toLowerCase().includes("summary") || spec.key === "notes" || val.length > 72;
    const input = isLong ? document.createElement("textarea") : document.createElement("input");
    input.id = inputId;
    input.className = isLong ? "textarea-input" : "text-input";
    if (input instanceof HTMLTextAreaElement) {
      input.rows = val.length > 100 ? 3 : 2;
    } else {
      input.type = "text";
    }
    input.value = val;

    const errMsg = document.createElement("p");
    errMsg.className = "field-error";
    errMsg.hidden = true;

    input.addEventListener("input", () => {
      const trimmed = input.value.trim();
      state.editedFields[spec.key] = input.value;
      if (trimmed) {
        card.classList.remove("needs-input", "has-error");
        errMsg.hidden = true;
        if (status !== "VERIFIED") {
          badge.className = "status-badge badge-VERIFIED";
          badge.textContent = "VERIFIED";
        }
      } else if (spec.required) {
        card.classList.add("needs-input");
        badge.className = "status-badge badge-NEEDS_HUMAN_INPUT";
        badge.textContent = "NEEDS_HUMAN_INPUT";
      }
    });

    card.append(labelRow, input, errMsg);

    if (ev?.quote) {
      const chip = document.createElement("button");
      chip.type = "button";
      chip.className = "evidence-chip";
      chip.title = "Scroll to and flash source element in active tab";

      const quoteSpan = document.createElement("span");
      quoteSpan.className = "evidence-quote";
      quoteSpan.textContent = `"${ev.quote}"`;

      const actionSpan = document.createElement("span");
      actionSpan.className = "evidence-action";
      actionSpan.textContent = ev.selector ? "Flash DOM" : "Quote";

      chip.append(quoteSpan, actionSpan);
      chip.addEventListener("click", async () => {
        if (!ev.selector) return;
        try {
          await sendMessage({
            type: "FLASH_SELECTOR",
            selector: ev.selector,
            expectedUrl: state.snapshot?.url,
          });
        } catch (err) {
          showNotice(err instanceof Error ? err.message : String(err), "warning");
        }
      });
      card.appendChild(chip);
    }

    els.fieldsContainer.appendChild(card);
  }
}

async function runExtraction() {
  if (!state.snapshot) return;
  const res = await sendMessage<{ result: ExtractResponse; daemonOnline: boolean }>({
    type: "EXTRACT_SNAPSHOT",
    schemaId: state.schemaId,
    customFields: state.settings.customFields,
    snapshot: state.snapshot,
  });
  state.extraction = res.result;
  state.editedFields = { ...res.result.fields };

  els.daemonStatusPill.textContent = res.daemonOnline ? "Daemon Online" : "Offline Fallback";
  els.daemonStatusPill.className = `daemon-pill ${res.daemonOnline ? "is-online" : "is-offline"}`;

  if (res.result.warnings?.length) {
    showNotice(res.result.warnings[0], "warning");
  } else {
    clearNotice();
  }
  renderExtraction();
}

els.toggleSettingsBtn.addEventListener("click", () => {
  const open = els.settingsDrawer.hidden;
  els.settingsDrawer.hidden = !open;
  els.toggleSettingsBtn.setAttribute("aria-expanded", String(open));
});

els.saveSettingsBtn.addEventListener("click", async () => {
  state.settings.daemonUrl = els.daemonUrlInput.value.trim().replace(/\/+$/, "") || DEFAULT_SETTINGS.daemonUrl;
  state.settings.targetUrl = els.targetUrlInput.value.trim() || `${state.settings.daemonUrl}/api/test-receiver`;
  state.settings.apiToken = els.apiTokenInput.value.trim();

  await chrome.storage.local.set({
    daemonUrl: state.settings.daemonUrl,
    targetUrl: state.settings.targetUrl,
    apiToken: state.settings.apiToken,
  });
  els.openConsoleLink.href = `${state.settings.daemonUrl}/`;
  els.receiptConsoleLink.href = `${state.settings.daemonUrl}/`;
  await refreshHealth();
  showNotice("Settings saved.", "success");
});

els.schemaSelect.addEventListener("change", async () => {
  state.schemaId = els.schemaSelect.value as SchemaID;
  renderCustomFields();
  if (state.snapshot) {
    await runExtraction();
  }
});

els.addCustomFieldBtn.addEventListener("click", async () => {
  const idx = state.settings.customFields.length + 1;
  state.settings.customFields.push({
    key: `customField${idx}`,
    label: `Custom Field ${idx}`,
    kind: "text",
  });
  await chrome.storage.local.set({ customFields: state.settings.customFields });
  renderCustomFields();
});

els.captureBtn.addEventListener("click", async () => {
  els.captureBtn.disabled = true;
  els.captureBtn.textContent = "Capturing...";
  els.receiptCard.hidden = true;
  try {
    const res = await sendMessage<{ snapshot: DOMSnapshot }>({ type: "CAPTURE_ACTIVE_TAB" });
    state.snapshot = res.snapshot;
    els.tabTitle.textContent = res.snapshot.title || "Captured Page";
    els.tabUrl.textContent = res.snapshot.url;
    await runExtraction();
  } catch (err) {
    showNotice(err instanceof Error ? err.message : String(err), "error");
  } finally {
    els.captureBtn.disabled = false;
    els.captureBtn.textContent = "Capture Active Tab";
  }
});

els.approveDispatchBtn.addEventListener("click", async () => {
  if (!state.snapshot || !state.extraction) return;

  const missing = validateRequiredFields(state.schemaId, state.settings.customFields, state.editedFields);
  if (missing.length > 0) {
    let firstInput: HTMLElement | null = null;
    for (const key of missing) {
      const card = els.fieldsContainer.querySelector<HTMLElement>(`.field-card[data-field-key="${key}"]`);
      if (card) {
        card.classList.add("has-error");
        const errEl = card.querySelector<HTMLElement>(".field-error");
        if (errEl) {
          errEl.textContent = "Required before dispatch.";
          errEl.hidden = false;
        }
        if (!firstInput) {
          firstInput = card.querySelector<HTMLElement>("input, textarea");
        }
      }
    }
    firstInput?.focus();
    showNotice(`Complete required fields before sending: ${missing.join(", ")}`, "error");
    return;
  }

  els.approveDispatchBtn.disabled = true;
  els.approveDispatchBtn.textContent = "Dispatching...";
  try {
    const res = await sendMessage<{ result: DispatchResult }>({
      type: "DISPATCH_PAYLOAD",
      payload: {
        targetUrl: state.settings.targetUrl,
        schemaId: state.schemaId,
        pageUrl: state.snapshot.url,
        pageTitle: state.snapshot.title,
        payload: state.editedFields,
        evidence: state.extraction.evidence,
        allowResend: els.allowResendChk.checked,
      },
    });
    const d = res.result.delivery;
    els.receiptCard.hidden = false;
    els.receiptStatusBadge.className = `status-badge badge-${d.status}`;
    els.receiptStatusBadge.textContent = res.result.deduplicated ? `${d.status} (DEDUP)` : d.status;
    els.receiptDeliveryId.textContent = d.id;
    els.receiptLatency.textContent = `HTTP ${d.lastHttpStatus || 0} / ${d.lastLatencyMs}ms`;
    els.receiptIdemKey.textContent = d.idempotencyKey;

    if (d.status === "DELIVERED") {
      showNotice("Approved payload delivered to webhook gateway.", "success");
    } else {
      showNotice(`Gateway queued delivery (${d.status}). Inspect or replay in the Replay Console.`, "warning");
    }
  } catch (err) {
    showNotice(err instanceof Error ? err.message : String(err), "error");
  } finally {
    els.approveDispatchBtn.disabled = false;
    els.approveDispatchBtn.textContent = "Approve & Send to Gateway";
  }
});

async function init() {
  await loadSettings();
  renderCustomFields();
  await Promise.all([refreshHealth(), refreshActiveTabMeta()]);
  if (typeof chrome !== "undefined" && chrome.tabs?.onActivated) {
    chrome.tabs.onActivated.addListener(() => {
      void refreshActiveTabMeta();
    });
  }
  if (typeof chrome !== "undefined" && chrome.tabs?.onUpdated) {
    chrome.tabs.onUpdated.addListener((_tabId, changeInfo) => {
      if (changeInfo.url || changeInfo.status === "complete") {
        void refreshActiveTabMeta();
      }
    });
  }
  // Ensure BUILTIN_SCHEMAS stays referenced for schema integrity.
  void BUILTIN_SCHEMAS;
}

init().catch((err) => {
  showNotice(err instanceof Error ? err.message : String(err), "error");
});
