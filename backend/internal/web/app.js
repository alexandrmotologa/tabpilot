const state = {
  deliveries: [],
  selectedId: null,
  selectedDelivery: null,
  selectedAttempts: [],
  originalPayloadText: "",
  editorSeedId: null,
  statusFilter: "ALL",
  searchQuery: "",
  receiverMode: "200",
  activeTab: "inspector",
  lastTableSig: "",
  apiToken: sessionStorage.getItem("tabpilot_api_token") || "",
};

const els = {
  modeButtons: document.querySelectorAll(".mode-btn"),
  statPills: document.querySelectorAll(".stat-pill"),
  statTotal: document.getElementById("statTotal"),
  statDelivered: document.getElementById("statDelivered"),
  statRetrying: document.getElementById("statRetrying"),
  statDeadLetter: document.getElementById("statDeadLetter"),
  searchInput: document.getElementById("searchInput"),
  refreshBtn: document.getElementById("refreshBtn"),
  n8nSchemaSelect: document.getElementById("n8nSchemaSelect"),
  exportN8NBtn: document.getElementById("exportN8NBtn"),
  toastBanner: document.getElementById("toastBanner"),
  authGateCard: document.getElementById("authGateCard"),
  apiTokenPromptInput: document.getElementById("apiTokenPromptInput"),
  unlockTokenBtn: document.getElementById("unlockTokenBtn"),
  queueMeta: document.getElementById("queueMeta"),
  emptyQueue: document.getElementById("emptyQueue"),
  seedSampleBtn: document.getElementById("seedSampleBtn"),
  queueTableWrap: document.getElementById("queueTableWrap"),
  deliveryRows: document.getElementById("deliveryRows"),
  tabBtns: document.querySelectorAll(".tab-btn"),
  tabInspector: document.getElementById("tabInspector"),
  tabReceiver: document.getElementById("tabReceiver"),
  selectedIdLabel: document.getElementById("selectedIdLabel"),
  inspectorEmpty: document.getElementById("inspectorEmpty"),
  inspectorContent: document.getElementById("inspectorContent"),
  detailId: document.getElementById("detailId"),
  detailStatusBadge: document.getElementById("detailStatusBadge"),
  detailIdemKey: document.getElementById("detailIdemKey"),
  detailTarget: document.getElementById("detailTarget"),
  detailSource: document.getElementById("detailSource"),
  payloadEditor: document.getElementById("payloadEditor"),
  payloadError: document.getElementById("payloadError"),
  replayOriginalBtn: document.getElementById("replayOriginalBtn"),
  replayEditedBtn: document.getElementById("replayEditedBtn"),
  diffViewer: document.getElementById("diffViewer"),
  evidenceList: document.getElementById("evidenceList"),
  attemptsList: document.getElementById("attemptsList"),
  receiverLogsList: document.getElementById("receiverLogsList"),
};

function showToast(message, kind = "success") {
  els.toastBanner.textContent = message;
  els.toastBanner.className = `toast ${kind === "error" ? "is-error" : "is-success"}`;
  els.toastBanner.hidden = false;
  clearTimeout(showToast._timer);
  showToast._timer = setTimeout(() => {
    els.toastBanner.hidden = true;
  }, 4500);
}

async function apiFetch(url, options = {}) {
  const headers = { "Content-Type": "application/json", ...(options.headers || {}) };
  if (state.apiToken) {
    headers["Authorization"] = `Bearer ${state.apiToken}`;
  }
  const res = await fetch(url, {
    ...options,
    headers,
  });
  const data = await res.json().catch(() => ({}));
  if (res.status === 401) {
    els.authGateCard.hidden = false;
    throw new Error(data.error || "API token required");
  }
  els.authGateCard.hidden = true;
  if (!res.ok && res.status !== 202) {
    throw new Error(data.error || `Request failed with HTTP ${res.status}`);
  }
  return data;
}

function formatTime(iso) {
  if (!iso) return "-";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function prettyJSON(raw) {
  try {
    return JSON.stringify(typeof raw === "string" ? JSON.parse(raw) : raw, null, 2);
  } catch {
    return String(raw || "");
  }
}

function computeLineDiff(originalText, currentText) {
  if (originalText === currentText) {
    return "No local edits to payload.";
  }
  const origLines = originalText.split("\n");
  const currLines = currentText.split("\n");
  const max = Math.max(origLines.length, currLines.length);
  const out = [];
  for (let i = 0; i < max; i++) {
    const a = origLines[i];
    const b = currLines[i];
    if (a === b) {
      out.push(`  ${a}`);
    } else {
      if (a !== undefined) out.push(`- ${a}`);
      if (b !== undefined) out.push(`+ ${b}`);
    }
  }
  return out.join("\n");
}

function renderReceiverMode() {
  els.modeButtons.forEach((btn) => {
    btn.classList.toggle("is-active", btn.dataset.mode === state.receiverMode);
  });
}

function renderDeliveries(stats) {
  els.statTotal.textContent = String(stats.total || 0);
  els.statDelivered.textContent = String(stats.delivered || 0);
  els.statRetrying.textContent = String(stats.retrying || 0);
  els.statDeadLetter.textContent = String(stats.deadLetter || 0);

  els.queueMeta.textContent = `${state.deliveries.length} ${state.deliveries.length === 1 ? "delivery" : "deliveries"}`;
  const empty = state.deliveries.length === 0;
  els.emptyQueue.hidden = !empty;
  els.queueTableWrap.hidden = empty;

  els.deliveryRows.innerHTML = "";
  for (const d of state.deliveries) {
    const tr = document.createElement("tr");
    tr.className = `delivery-row ${d.id === state.selectedId ? "is-selected" : ""}`;
    tr.tabIndex = 0;
    tr.addEventListener("click", () => selectDelivery(d.id));
    tr.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        selectDelivery(d.id);
      }
    });

    const tdStatus = document.createElement("td");
    const badge = document.createElement("span");
    badge.className = `status-badge status-${d.status}`;
    badge.textContent = d.status;
    tdStatus.appendChild(badge);

    const tdSchema = document.createElement("td");
    const wrap = document.createElement("div");
    wrap.className = "schema-cell";
    const sName = document.createElement("span");
    sName.className = "schema-name";
    sName.textContent = d.schemaId;
    const tUrl = document.createElement("span");
    tUrl.className = "target-sub mono";
    tUrl.textContent = d.targetUrl;
    wrap.append(sName, tUrl);
    tdSchema.appendChild(wrap);

    const tdAttempts = document.createElement("td");
    tdAttempts.className = "mono tabular";
    tdAttempts.textContent = `${d.attemptCount}/${d.maxAttempts}`;

    const tdLatency = document.createElement("td");
    tdLatency.className = "mono tabular";
    tdLatency.textContent = `${d.lastLatencyMs}ms`;

    const tdUpdated = document.createElement("td");
    tdUpdated.className = "mono tabular";
    tdUpdated.textContent = formatTime(d.updatedAt);

    const tdAction = document.createElement("td");
    tdAction.className = "col-action";
    const replayBtn = document.createElement("button");
    replayBtn.type = "button";
    replayBtn.className = "btn-inline";
    replayBtn.append(document.createTextNode("Replay Now"));
    const srSpan = document.createElement("span");
    srSpan.className = "sr-only";
    srSpan.textContent = ` ${d.id}`;
    replayBtn.appendChild(srSpan);
    replayBtn.addEventListener("click", async (e) => {
      e.stopPropagation();
      await runReplay(d.id, null);
    });
    tdAction.appendChild(replayBtn);

    tr.append(tdStatus, tdSchema, tdAttempts, tdLatency, tdUpdated, tdAction);
    els.deliveryRows.appendChild(tr);
  }
}

function renderInspector() {
  const d = state.selectedDelivery;
  if (!d) {
    els.selectedIdLabel.textContent = "No selection";
    els.inspectorEmpty.hidden = false;
    els.inspectorContent.hidden = true;
    return;
  }

  els.selectedIdLabel.textContent = d.id;
  els.inspectorEmpty.hidden = true;
  els.inspectorContent.hidden = false;

  els.detailId.textContent = d.id;
  els.detailStatusBadge.className = `status-badge status-${d.status}`;
  els.detailStatusBadge.textContent = d.status;
  els.detailIdemKey.textContent = d.idempotencyKey;
  els.detailTarget.textContent = d.targetUrl;
  els.detailSource.textContent = d.pageTitle ? `${d.pageTitle} (${d.pageUrl})` : d.pageUrl || "-";

  const formattedOriginal = prettyJSON(d.originalPayloadJson || d.payloadJson);
  const formattedCurrent = prettyJSON(d.payloadJson);
  state.originalPayloadText = formattedOriginal;

  if (state.editorSeedId !== d.id || document.activeElement !== els.payloadEditor) {
    state.editorSeedId = d.id;
    els.payloadEditor.value = formattedCurrent;
  }
  els.diffViewer.textContent = computeLineDiff(state.originalPayloadText, els.payloadEditor.value);

  renderEvidence(d.evidenceJson);

  els.attemptsList.innerHTML = "";
  if (state.selectedAttempts.length === 0) {
    const li = document.createElement("li");
    li.className = "attempt-card";
    li.textContent = "No delivery attempts recorded.";
    els.attemptsList.appendChild(li);
  } else {
    for (const a of state.selectedAttempts) {
      const li = document.createElement("li");
      li.className = "attempt-card";

      const head = document.createElement("div");
      head.className = "attempt-head";
      const left = document.createElement("strong");
      left.className = "mono tabular";
      left.textContent = `Attempt #${a.attemptNo} - HTTP ${a.httpStatus || 0} (${a.latencyMs}ms)`;
      const right = document.createElement("span");
      right.className = "mono tabular meta-text";
      right.textContent = formatTime(a.createdAt);
      head.append(left, right);

      const snippet = document.createElement("p");
      snippet.className = "attempt-snippet mono";
      snippet.textContent = a.responseSnippet || a.errorMessage || "OK";

      li.append(head, snippet);
      els.attemptsList.appendChild(li);
    }
  }
}

function renderReceiverLogs(logs) {
  els.receiverLogsList.innerHTML = "";
  if (!logs || logs.length === 0) {
    const li = document.createElement("li");
    li.className = "attempt-card";
    li.textContent = "No requests received at /api/test-receiver yet.";
    els.receiverLogsList.appendChild(li);
    return;
  }
  for (const log of logs) {
    const li = document.createElement("li");
    li.className = "attempt-card";
    const head = document.createElement("div");
    head.className = "attempt-head";
    const left = document.createElement("strong");
    left.className = "mono tabular";
    left.textContent = `HTTP ${log.httpStatus} · ${log.schemaId || "PAYLOAD"} · HMAC ${log.hmacValid ? "VALID" : "INVALID"}`;
    const right = document.createElement("span");
    right.className = "mono tabular meta-text";
    right.textContent = formatTime(log.receivedAt);
    head.append(left, right);

    const body = document.createElement("p");
    body.className = "attempt-snippet mono";
    body.textContent = log.bodyPreview;
    li.append(head, body);
    els.receiverLogsList.appendChild(li);
  }
}

function renderEvidence(rawEvidence) {
  els.evidenceList.innerHTML = "";
  let parsed = {};
  try {
    parsed = typeof rawEvidence === "string" ? JSON.parse(rawEvidence || "{}") : (rawEvidence || {});
  } catch {
    parsed = {};
  }
  const entries = Object.entries(parsed);
  if (entries.length === 0) {
    const li = document.createElement("li");
    li.className = "attempt-card";
    li.textContent = "No DOM evidence attached to this delivery.";
    els.evidenceList.appendChild(li);
    return;
  }
  for (const [key, ev] of entries) {
    const li = document.createElement("li");
    li.className = "attempt-card";
    const head = document.createElement("div");
    head.className = "evidence-row-head";
    const name = document.createElement("strong");
    name.className = "mono";
    name.textContent = key;
    const badge = document.createElement("span");
    const status = ev?.status || "EMPTY";
    badge.className = `status-badge status-${status === "VERIFIED" ? "DELIVERED" : status === "NEEDS_HUMAN_INPUT" ? "RETRYING" : "PENDING"}`;
    badge.textContent = status;
    head.append(name, badge);
    li.appendChild(head);

    if (ev?.quote) {
      const q = document.createElement("p");
      q.className = "attempt-snippet";
      q.textContent = `"${ev.quote}"`;
      li.appendChild(q);
    }
    if (ev?.selector) {
      const sel = document.createElement("p");
      sel.className = "evidence-selector mono";
      sel.textContent = `Selector: ${ev.selector}`;
      li.appendChild(sel);
    }
    els.evidenceList.appendChild(li);
  }
}

async function loadDeliveries() {
  const params = new URLSearchParams();
  if (state.statusFilter !== "ALL") params.set("status", state.statusFilter);
  if (state.searchQuery.trim()) params.set("q", state.searchQuery.trim());

  const data = await apiFetch(`/api/deliveries?${params.toString()}`);
  state.deliveries = data.deliveries || [];
  const sig = JSON.stringify({
    s: state.selectedId,
    st: data.stats,
    d: state.deliveries.map((x) => [x.id, x.status, x.attemptCount, x.updatedAt]),
  });
  if (sig !== state.lastTableSig) {
    state.lastTableSig = sig;
    renderDeliveries(data.stats || {});
  }

  if (state.selectedId) {
    const exists = state.deliveries.some((d) => d.id === state.selectedId);
    if (exists) {
      await selectDelivery(state.selectedId, false);
    }
  } else if (state.deliveries.length > 0) {
    await selectDelivery(state.deliveries[0].id, true);
  } else {
    state.selectedDelivery = null;
    state.selectedAttempts = [];
    renderInspector();
  }
}

async function selectDelivery(id, resetEditor = true) {
  state.selectedId = id;
  if (resetEditor) {
    state.originalPayloadText = "";
  }
  const data = await apiFetch(`/api/deliveries/${encodeURIComponent(id)}`);
  state.selectedDelivery = data.delivery;
  state.selectedAttempts = data.attempts || [];
  renderDeliveries({
    total: Number(els.statTotal.textContent),
    delivered: Number(els.statDelivered.textContent),
    retrying: Number(els.statRetrying.textContent),
    deadLetter: Number(els.statDeadLetter.textContent),
  });
  renderInspector();
}

async function loadReceiverStatus() {
  const data = await apiFetch("/api/test-receiver/mode");
  state.receiverMode = data.mode || "200";
  renderReceiverMode();
  renderReceiverLogs(data.logs || []);
}

async function runReplay(id, editedPayload) {
  try {
    const body = editedPayload ? { payload: editedPayload } : {};
    const res = await apiFetch(`/api/replay/${encodeURIComponent(id)}`, {
      method: "POST",
      body: JSON.stringify(body),
    });
    const st = res.delivery?.status || "UPDATED";
    showToast(`Replay finished with status ${st}`, st === "DELIVERED" ? "success" : "error");
    await Promise.all([loadDeliveries(), loadReceiverStatus()]);
    if (state.selectedId === id) {
      await selectDelivery(id, true);
    }
  } catch (err) {
    showToast(err.message, "error");
  }
}

els.modeButtons.forEach((btn) => {
  btn.addEventListener("click", async () => {
    try {
      const mode = btn.dataset.mode;
      await apiFetch("/api/test-receiver/mode", {
        method: "POST",
        body: JSON.stringify({ mode }),
      });
      state.receiverMode = mode;
      renderReceiverMode();
      showToast(`Test receiver switched to mode ${mode}`);
    } catch (err) {
      showToast(err.message, "error");
    }
  });
});

els.statPills.forEach((pill) => {
  pill.addEventListener("click", async () => {
    state.statusFilter = pill.dataset.status;
    els.statPills.forEach((p) => p.classList.toggle("is-active", p === pill));
    await loadDeliveries();
  });
});

els.searchInput.addEventListener("input", () => {
  clearTimeout(els.searchInput._t);
  els.searchInput._t = setTimeout(() => {
    state.searchQuery = els.searchInput.value;
    loadDeliveries();
  }, 200);
});

els.refreshBtn.addEventListener("click", async () => {
  await Promise.all([loadDeliveries(), loadReceiverStatus()]);
});

els.unlockTokenBtn.addEventListener("click", async () => {
  state.apiToken = els.apiTokenPromptInput.value.trim();
  sessionStorage.setItem("tabpilot_api_token", state.apiToken);
  try {
    await Promise.all([loadDeliveries(), loadReceiverStatus()]);
    showToast("Console unlocked.", "success");
  } catch (err) {
    showToast(err.message, "error");
  }
});

els.exportN8NBtn.addEventListener("click", async () => {
  const schema = els.n8nSchemaSelect.value;
  if (!state.apiToken) {
    window.location.href = `/api/n8n/${encodeURIComponent(schema)}?download=1`;
    return;
  }
  try {
    const wf = await apiFetch(`/api/n8n/${encodeURIComponent(schema)}`);
    const blob = new Blob([JSON.stringify(wf, null, 2)], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `tabpilot_${schema.toLowerCase()}_n8n.json`;
    a.click();
    URL.revokeObjectURL(url);
  } catch (err) {
    showToast(err.message, "error");
  }
});

els.payloadEditor.addEventListener("input", () => {
  els.payloadError.hidden = true;
  els.diffViewer.textContent = computeLineDiff(state.originalPayloadText, els.payloadEditor.value);
});

els.replayOriginalBtn.addEventListener("click", async () => {
  if (!state.selectedId) return;
  await runReplay(state.selectedId, null);
});

els.replayEditedBtn.addEventListener("click", async () => {
  if (!state.selectedId) return;
  try {
    const parsed = JSON.parse(els.payloadEditor.value);
    els.payloadError.hidden = true;
    await runReplay(state.selectedId, parsed);
  } catch (err) {
    els.payloadError.textContent = `Invalid JSON: ${err.message}`;
    els.payloadError.hidden = false;
  }
});

els.tabBtns.forEach((btn) => {
  btn.addEventListener("click", () => {
    const target = btn.dataset.tab;
    state.activeTab = target;
    els.tabBtns.forEach((b) => {
      const active = b.dataset.tab === target;
      b.classList.toggle("is-active", active);
      b.setAttribute("aria-selected", String(active));
    });
    els.tabInspector.hidden = target !== "inspector";
    els.tabReceiver.hidden = target !== "receiver";
  });
});

els.seedSampleBtn.addEventListener("click", async () => {
  try {
    const receiverUrl = `${window.location.origin}/api/test-receiver`;
    await apiFetch("/api/dispatch", {
      method: "POST",
      body: JSON.stringify({
        targetUrl: receiverUrl,
        schemaId: "CRM_LEAD",
        pageUrl: "https://example.com/fixtures/crm-lead",
        pageTitle: "Sample Lead Fixture",
        allowResend: true,
        payload: {
          fullName: "Elena Vance",
          roleTitle: "VP of Revenue Operations",
          company: "Northstar Logistics",
          email: "elena.vance@northstar-logistics.example",
          phone: "+1 415 555 0192",
          sourceUrl: "https://example.com/fixtures/crm-lead",
          intentSummary: "Requested enterprise quote for 45 seats.",
        },
      }),
    });
    showToast("Dispatched sample CRM_LEAD payload to local test receiver");
    await Promise.all([loadDeliveries(), loadReceiverStatus()]);
  } catch (err) {
    showToast(err.message, "error");
  }
});

async function bootstrap() {
  try {
    await Promise.all([loadDeliveries(), loadReceiverStatus()]);
  } catch (err) {
    showToast(err.message, "error");
  }
  setInterval(() => {
    loadDeliveries().catch(() => {});
    loadReceiverStatus().catch(() => {});
  }, 3000);
}

bootstrap();
