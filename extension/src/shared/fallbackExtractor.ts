import {
  BUILTIN_SCHEMAS,
  type DOMSnapshot,
  type ExtractResponse,
  type FieldEvidence,
  type FieldSpec,
  type SchemaDef,
  type SchemaID,
} from "./types";

const EMAIL_RE = /[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/;
const PHONE_RE = /(?:\+?\d{1,3}[\s.-]?)?(?:\(?\d{2,4}\)?[\s.-]?)\d{3,4}[\s.-]?\d{3,4}/;
const CURRENCY_RE = /(?:[$€£¥]|USD|EUR|GBP|RON|CAD|AUD)\s*\d[\d,]*(?:\.\d{1,2})?|\d[\d,]*(?:\.\d{1,2})?\s*(?:USD|EUR|GBP|RON|CAD|AUD)/;
const TICKET_RE = /\b(?:INC|TKT|ORD|CASE|REQ|SUP|QUOTE|QT|PO)[-#]?\d{3,8}\b/;
const DATE_RE = /\b(?:\d{4}-\d{2}-\d{2}|(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)[a-z]*\s+\d{1,2},?\s+\d{4}|\d{1,2}\/\d{1,2}\/\d{4})\b/;
const YEARS_RE = /\b(\d{1,2}\+?)\s*(?:years?|yrs?)\b/i;

const ALIASES: Record<string, string[]> = {
  fullName: ["full name", "contact name", "lead name", "name", "contact"],
  roleTitle: ["role", "title", "job title", "position", "headline"],
  company: ["company", "organization", "org", "account", "employer"],
  email: ["email", "work email", "e-mail", "contact email"],
  phone: ["phone", "mobile", "tel", "telephone", "direct line"],
  sourceUrl: ["source url", "website", "company url", "linkedin", "source"],
  intentSummary: ["intent", "summary", "inquiry", "message", "notes", "request"],
  customerEmail: ["customer email", "requester", "from", "email", "customer"],
  accountTier: ["account tier", "tier", "plan", "subscription"],
  severity: ["severity", "priority", "urgency", "impact"],
  orderOrTicketId: ["ticket id", "order id", "ticket", "order", "case id", "reference"],
  issueSummary: ["issue summary", "issue", "problem", "subject", "description"],
  requestedAction: ["requested action", "action", "resolution", "next step"],
  vendorName: ["vendor", "supplier", "vendor name", "seller"],
  skuOrService: ["sku", "service", "item", "product", "line item"],
  unitPrice: ["unit price", "price", "rate", "cost", "amount"],
  currency: ["currency"],
  incotermOrTerms: ["incoterm", "terms", "payment terms", "delivery terms"],
  validUntil: ["valid until", "expires", "expiration", "quote valid"],
  candidateName: ["candidate", "candidate name", "applicant", "name"],
  profileUrl: ["profile url", "linkedin", "github", "portfolio", "profile"],
  skills: ["skills", "tech stack", "stack", "competencies"],
  yearsExperience: ["years experience", "experience", "tenure"],
  location: ["location", "city", "region", "timezone"],
  notes: ["notes", "summary", "bio", "highlights"],
};

export function resolveSchemaDef(schemaId: SchemaID, customFields: FieldSpec[]): SchemaDef {
  if (schemaId !== "CUSTOM") {
    return BUILTIN_SCHEMAS[schemaId];
  }
  return {
    id: "CUSTOM",
    name: "Custom Schema",
    description: "User-defined extraction fields.",
    fields: customFields.map((f) => ({
      ...f,
      verbatim:
        f.verbatim ||
        f.kind === "email" ||
        f.kind === "phone" ||
        f.kind === "url" ||
        f.kind === "currency",
    })),
  };
}

export function validateRequiredFields(
  schemaId: SchemaID,
  customFields: FieldSpec[],
  values: Record<string, string>
): string[] {
  const def = resolveSchemaDef(schemaId, customFields);
  const missing: string[] = [];
  for (const spec of def.fields) {
    if (spec.required && !(values[spec.key] || "").trim()) {
      missing.push(spec.key);
    }
  }
  return missing;
}

export function extractDeterministicLocal(
  schemaId: SchemaID,
  customFields: FieldSpec[],
  snapshot: DOMSnapshot
): ExtractResponse {
  const def = resolveSchemaDef(schemaId, customFields);
  const labeled: Array<{ label: string; value: string; quote: string; selector: string }> = [];

  for (const c of snapshot.chunks) {
    if (c.label && c.text) {
      labeled.push({
        label: c.label.toLowerCase().trim(),
        value: c.text.trim(),
        quote: c.text,
        selector: c.selector,
      });
    }
    for (const line of c.text.split("\n")) {
      const idx = line.indexOf(":");
      if (idx > 0 && idx <= 42) {
        const k = line.slice(0, idx).trim().toLowerCase();
        const v = line.slice(idx + 1).trim();
        if (k && v && !v.startsWith("//")) {
          labeled.push({ label: k, value: v, quote: line.trim(), selector: c.selector });
        }
      }
    }
  }

  const corpus = [
    snapshot.url,
    snapshot.title,
    snapshot.rawText,
    ...snapshot.chunks.map((c) => `${c.label || ""} ${c.text} ${c.href || ""}`),
  ].join("\n");

  const fields: Record<string, string> = {};
  const evidence: Record<string, FieldEvidence> = {};
  const needsHumanInput: string[] = [];

  for (const f of def.fields) {
    let value = "";
    let quote = "";
    let selector = "";

    const keyAliases = [f.label.toLowerCase(), f.key.toLowerCase(), ...(ALIASES[f.key] || [])];
    for (const alias of keyAliases) {
      const match = labeled.find((l) => l.label === alias || l.label.includes(alias));
      if (match) {
        value = match.value;
        quote = match.quote;
        selector = match.selector;
        if (f.kind === "email") {
          const m = value.match(EMAIL_RE);
          if (m) value = m[0];
        }
        break;
      }
    }

    if (!value) {
      if (f.kind === "email") {
        const chunk = snapshot.chunks.find(
          (c) => (c.href || "").toLowerCase().startsWith("mailto:") || EMAIL_RE.test(c.text)
        );
        if (chunk) {
          const raw = (chunk.href || "").replace(/^mailto:/i, "").split("?")[0];
          const m = raw.match(EMAIL_RE) || chunk.text.match(EMAIL_RE);
          if (m) {
            value = m[0];
            quote = chunk.text;
            selector = chunk.selector;
          }
        }
      } else if (f.kind === "phone") {
        const chunk = snapshot.chunks.find(
          (c) => (c.href || "").toLowerCase().startsWith("tel:") || PHONE_RE.test(c.text)
        );
        if (chunk) {
          const raw = (chunk.href || "").replace(/^tel:/i, "").trim();
          const m = raw || (chunk.text.match(PHONE_RE)?.[0] ?? "");
          if (m.replace(/\D/g, "").length >= 7) {
            value = m.trim();
            quote = chunk.text;
            selector = chunk.selector;
          }
        }
      } else if (f.kind === "url") {
        if (f.key === "profileUrl") {
          const profile = snapshot.chunks.find(
            (c) =>
              c.href &&
              (c.href.toLowerCase().includes("linkedin.com") || c.href.toLowerCase().includes("github.com"))
          );
          if (profile?.href) {
            value = profile.href;
            quote = profile.text;
            selector = profile.selector;
          }
        }
        if (!value && snapshot.url) {
          value = snapshot.url;
          quote = snapshot.title;
        }
      } else if (f.kind === "currency") {
        const chunk = snapshot.chunks.find((c) => CURRENCY_RE.test(c.text));
        if (chunk) {
          const m = chunk.text.match(CURRENCY_RE);
          if (m) {
            value = m[0].trim();
            quote = chunk.text;
            selector = chunk.selector;
          }
        }
      }
    }

    if (!value) {
      if (f.key === "fullName" || f.key === "candidateName" || f.key === "vendorName") {
        const h = snapshot.chunks.find((c) => c.tag === "h1" || c.tag === "h2");
        if (h) {
          value = h.text;
          quote = h.text;
          selector = h.selector;
        }
      } else if (f.key === "orderOrTicketId") {
        const m = corpus.match(TICKET_RE);
        if (m) {
          value = m[0];
          const c = snapshot.chunks.find((ch) => ch.text.includes(value));
          if (c) {
            quote = c.text;
            selector = c.selector;
          }
        }
      } else if (f.key === "validUntil") {
        const m = corpus.match(DATE_RE);
        if (m) {
          value = m[0];
          const c = snapshot.chunks.find((ch) => ch.text.includes(value));
          if (c) {
            quote = c.text;
            selector = c.selector;
          }
        }
      } else if (f.key === "yearsExperience") {
        const m = corpus.match(YEARS_RE);
        if (m) {
          value = m[0];
          const c = snapshot.chunks.find((ch) => ch.text.includes(value));
          if (c) {
            quote = c.text;
            selector = c.selector;
          }
        }
      } else if (f.key === "intentSummary" || f.key === "issueSummary" || f.key === "notes") {
        const p = snapshot.chunks.find(
          (c) => (c.tag === "p" || c.tag === "blockquote" || c.tag === "article") && c.text.length >= 30
        );
        if (p) {
          value = p.text.length > 220 ? `${p.text.slice(0, 220)}...` : p.text;
          quote = p.text;
          selector = p.selector;
        }
      }
    }

    fields[f.key] = value;
    if (value) {
      evidence[f.key] = { value, quote, selector, status: "VERIFIED" };
    } else if (f.required) {
      evidence[f.key] = { value: "", status: "NEEDS_HUMAN_INPUT" };
      needsHumanInput.push(f.key);
    } else {
      evidence[f.key] = { value: "", status: "EMPTY" };
    }
  }

  return {
    schemaId,
    mode: "deterministic-local",
    fields,
    evidence,
    needsHumanInput,
  };
}
