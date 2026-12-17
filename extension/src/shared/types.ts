export type SchemaID =
  | "CRM_LEAD"
  | "SUPPORT_ESCALATION"
  | "VENDOR_QUOTE"
  | "CANDIDATE_INTAKE"
  | "CUSTOM";

export type FieldKind = "text" | "email" | "phone" | "url" | "currency";

export interface FieldSpec {
  key: string;
  label: string;
  kind: FieldKind;
  required?: boolean;
  verbatim?: boolean;
}

export interface SchemaDef {
  id: SchemaID;
  name: string;
  description: string;
  fields: FieldSpec[];
}

export interface DOMChunk {
  index: number;
  tag: string;
  selector: string;
  label?: string;
  text: string;
  href?: string;
}

export interface DOMSnapshot {
  url: string;
  title: string;
  capturedAt: string;
  chunks: DOMChunk[];
  rawText: string;
  truncated: boolean;
}

export interface FieldEvidence {
  value: string;
  quote?: string;
  selector?: string;
  status: "VERIFIED" | "NEEDS_HUMAN_INPUT" | "EMPTY";
}

export interface ExtractResponse {
  schemaId: SchemaID;
  mode: string;
  provider?: string;
  fields: Record<string, string>;
  evidence: Record<string, FieldEvidence>;
  needsHumanInput: string[];
  warnings?: string[];
}

export interface DeliveryRecord {
  id: string;
  idempotencyKey: string;
  schemaId: string;
  targetUrl: string;
  pageUrl: string;
  pageTitle: string;
  status: "PENDING" | "RETRYING" | "DELIVERED" | "DEAD_LETTER";
  attemptCount: number;
  maxAttempts: number;
  lastHttpStatus: number;
  lastLatencyMs: number;
  lastError: string;
}

export interface DispatchResult {
  delivery: DeliveryRecord;
  deduplicated: boolean;
}

export interface ExtensionSettings {
  daemonUrl: string;
  targetUrl: string;
  apiToken: string;
  customFields: FieldSpec[];
}

export const DEFAULT_SETTINGS: ExtensionSettings = {
  daemonUrl: "http://127.0.0.1:8787",
  targetUrl: "http://127.0.0.1:8787/api/test-receiver",
  apiToken: "",
  customFields: [
    { key: "contactName", label: "Contact Name", kind: "text", required: true },
    { key: "contactEmail", label: "Contact Email", kind: "email", required: true, verbatim: true },
    { key: "amount", label: "Amount", kind: "currency", verbatim: true },
  ],
};

export const BUILTIN_SCHEMAS: Record<Exclude<SchemaID, "CUSTOM">, SchemaDef> = {
  CRM_LEAD: {
    id: "CRM_LEAD",
    name: "CRM Lead",
    description: "B2B contact and intent record from profile, inbox, or company pages.",
    fields: [
      { key: "fullName", label: "Full Name", kind: "text", required: true },
      { key: "roleTitle", label: "Role Title", kind: "text" },
      { key: "company", label: "Company", kind: "text" },
      { key: "email", label: "Email", kind: "email", required: true, verbatim: true },
      { key: "phone", label: "Phone", kind: "phone", verbatim: true },
      { key: "sourceUrl", label: "Source URL", kind: "url", verbatim: true },
      { key: "intentSummary", label: "Intent Summary", kind: "text" },
    ],
  },
  SUPPORT_ESCALATION: {
    id: "SUPPORT_ESCALATION",
    name: "Support Escalation",
    description: "Customer incident summary with account tier, severity, and ticket reference.",
    fields: [
      { key: "customerEmail", label: "Customer Email", kind: "email", required: true, verbatim: true },
      { key: "accountTier", label: "Account Tier", kind: "text" },
      { key: "severity", label: "Severity", kind: "text", required: true },
      { key: "orderOrTicketId", label: "Order or Ticket ID", kind: "text", required: true },
      { key: "issueSummary", label: "Issue Summary", kind: "text", required: true },
      { key: "requestedAction", label: "Requested Action", kind: "text" },
    ],
  },
  VENDOR_QUOTE: {
    id: "VENDOR_QUOTE",
    name: "Vendor Quote",
    description: "Procurement pricing and commercial terms extracted from supplier portals.",
    fields: [
      { key: "vendorName", label: "Vendor Name", kind: "text", required: true },
      { key: "skuOrService", label: "SKU or Service", kind: "text", required: true },
      { key: "unitPrice", label: "Unit Price", kind: "currency", required: true, verbatim: true },
      { key: "currency", label: "Currency", kind: "text", verbatim: true },
      { key: "incotermOrTerms", label: "Incoterm or Terms", kind: "text" },
      { key: "validUntil", label: "Valid Until", kind: "text" },
    ],
  },
  CANDIDATE_INTAKE: {
    id: "CANDIDATE_INTAKE",
    name: "Candidate Intake",
    description: "Recruiting intake record with profile URL, skills, and experience.",
    fields: [
      { key: "candidateName", label: "Candidate Name", kind: "text", required: true },
      { key: "profileUrl", label: "Profile URL", kind: "url", required: true, verbatim: true },
      { key: "skills", label: "Skills", kind: "text" },
      { key: "yearsExperience", label: "Years Experience", kind: "text" },
      { key: "location", label: "Location", kind: "text" },
      { key: "notes", label: "Notes", kind: "text" },
    ],
  },
};

export function isRestrictedTabUrl(rawUrl?: string): boolean {
  if (!rawUrl) return true;
  const lower = rawUrl.toLowerCase();
  return (
    lower.startsWith("chrome://") ||
    lower.startsWith("edge://") ||
    lower.startsWith("chrome-extension://") ||
    lower.startsWith("about:") ||
    lower.startsWith("devtools://") ||
    lower.startsWith("view-source:") ||
    lower.startsWith("https://chromewebstore.google.com") ||
    lower.startsWith("https://chrome.google.com/webstore")
  );
}
