package schemas

import (
	"fmt"
	"strings"
)

type SchemaID string

const (
	SchemaCRMLead           SchemaID = "CRM_LEAD"
	SchemaSupportEscalation SchemaID = "SUPPORT_ESCALATION"
	SchemaVendorQuote       SchemaID = "VENDOR_QUOTE"
	SchemaCandidateIntake   SchemaID = "CANDIDATE_INTAKE"
	SchemaCustom            SchemaID = "CUSTOM"
)

type FieldKind string

const (
	KindText     FieldKind = "text"
	KindEmail    FieldKind = "email"
	KindPhone    FieldKind = "phone"
	KindURL      FieldKind = "url"
	KindCurrency FieldKind = "currency"
)

type FieldSpec struct {
	Key      string    `json:"key"`
	Label    string    `json:"label"`
	Kind     FieldKind `json:"kind"`
	Required bool      `json:"required"`
	Verbatim bool      `json:"verbatim"`
}

type SchemaDef struct {
	ID          SchemaID    `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Fields      []FieldSpec `json:"fields"`
}

type DOMChunk struct {
	Index    int    `json:"index"`
	Tag      string `json:"tag"`
	Selector string `json:"selector"`
	Label    string `json:"label,omitempty"`
	Text     string `json:"text"`
	Href     string `json:"href,omitempty"`
}

type DOMSnapshot struct {
	URL        string     `json:"url"`
	Title      string     `json:"title"`
	CapturedAt string     `json:"capturedAt"`
	Chunks     []DOMChunk `json:"chunks"`
	RawText    string     `json:"rawText"`
	Truncated  bool       `json:"truncated"`
}

type FieldEvidence struct {
	Value    string `json:"value"`
	Quote    string `json:"quote,omitempty"`
	Selector string `json:"selector,omitempty"`
	Status   string `json:"status"` // VERIFIED, NEEDS_HUMAN_INPUT, EMPTY
}

type ExtractRequest struct {
	SchemaID     SchemaID    `json:"schemaId"`
	CustomFields []FieldSpec `json:"customFields,omitempty"`
	Snapshot     DOMSnapshot `json:"snapshot"`
}

type ExtractResponse struct {
	SchemaID        SchemaID                 `json:"schemaId"`
	Mode            string                   `json:"mode"` // deterministic, llm+verbatim
	Provider        string                   `json:"provider,omitempty"`
	Fields          map[string]string        `json:"fields"`
	Evidence        map[string]FieldEvidence `json:"evidence"`
	NeedsHumanInput []string                 `json:"needsHumanInput"`
	Warnings        []string                 `json:"warnings,omitempty"`
}

var BuiltinSchemas = map[SchemaID]SchemaDef{
	SchemaCRMLead: {
		ID:          SchemaCRMLead,
		Name:        "CRM Lead",
		Description: "B2B contact and intent record from profile, inbox, or company pages.",
		Fields: []FieldSpec{
			{Key: "fullName", Label: "Full Name", Kind: KindText, Required: true},
			{Key: "roleTitle", Label: "Role Title", Kind: KindText},
			{Key: "company", Label: "Company", Kind: KindText},
			{Key: "email", Label: "Email", Kind: KindEmail, Required: true, Verbatim: true},
			{Key: "phone", Label: "Phone", Kind: KindPhone, Verbatim: true},
			{Key: "sourceUrl", Label: "Source URL", Kind: KindURL, Verbatim: true},
			{Key: "intentSummary", Label: "Intent Summary", Kind: KindText},
		},
	},
	SchemaSupportEscalation: {
		ID:          SchemaSupportEscalation,
		Name:        "Support Escalation",
		Description: "Customer incident summary with account tier, severity, and ticket reference.",
		Fields: []FieldSpec{
			{Key: "customerEmail", Label: "Customer Email", Kind: KindEmail, Required: true, Verbatim: true},
			{Key: "accountTier", Label: "Account Tier", Kind: KindText},
			{Key: "severity", Label: "Severity", Kind: KindText, Required: true},
			{Key: "orderOrTicketId", Label: "Order or Ticket ID", Kind: KindText, Required: true},
			{Key: "issueSummary", Label: "Issue Summary", Kind: KindText, Required: true},
			{Key: "requestedAction", Label: "Requested Action", Kind: KindText},
		},
	},
	SchemaVendorQuote: {
		ID:          SchemaVendorQuote,
		Name:        "Vendor Quote",
		Description: "Procurement pricing and commercial terms extracted from supplier portals.",
		Fields: []FieldSpec{
			{Key: "vendorName", Label: "Vendor Name", Kind: KindText, Required: true},
			{Key: "skuOrService", Label: "SKU or Service", Kind: KindText, Required: true},
			{Key: "unitPrice", Label: "Unit Price", Kind: KindCurrency, Required: true, Verbatim: true},
			{Key: "currency", Label: "Currency", Kind: KindText, Verbatim: true},
			{Key: "incotermOrTerms", Label: "Incoterm or Terms", Kind: KindText},
			{Key: "validUntil", Label: "Valid Until", Kind: KindText},
		},
	},
	SchemaCandidateIntake: {
		ID:          SchemaCandidateIntake,
		Name:        "Candidate Intake",
		Description: "Recruiting intake record with profile URL, skills, and experience.",
		Fields: []FieldSpec{
			{Key: "candidateName", Label: "Candidate Name", Kind: KindText, Required: true},
			{Key: "profileUrl", Label: "Profile URL", Kind: KindURL, Required: true, Verbatim: true},
			{Key: "skills", Label: "Skills", Kind: KindText},
			{Key: "yearsExperience", Label: "Years Experience", Kind: KindText},
			{Key: "location", Label: "Location", Kind: KindText},
			{Key: "notes", Label: "Notes", Kind: KindText},
		},
	},
}

func ResolveSchema(id SchemaID, custom []FieldSpec) (SchemaDef, error) {
	if def, ok := BuiltinSchemas[id]; ok {
		return def, nil
	}
	if id == SchemaCustom {
		if len(custom) == 0 {
			return SchemaDef{}, fmt.Errorf("custom schema requires at least one field")
		}
		cleaned := make([]FieldSpec, 0, len(custom))
		for _, f := range custom {
			key := strings.TrimSpace(f.Key)
			if key == "" {
				continue
			}
			label := strings.TrimSpace(f.Label)
			if label == "" {
				label = key
			}
			kind := f.Kind
			if kind == "" {
				kind = KindText
			}
			verbatim := f.Verbatim || kind == KindEmail || kind == KindPhone || kind == KindURL || kind == KindCurrency
			cleaned = append(cleaned, FieldSpec{
				Key:      key,
				Label:    label,
				Kind:     kind,
				Required: f.Required,
				Verbatim: verbatim,
			})
		}
		if len(cleaned) == 0 {
			return SchemaDef{}, fmt.Errorf("custom schema contains no valid field keys")
		}
		return SchemaDef{
			ID:          SchemaCustom,
			Name:        "Custom Schema",
			Description: "User-defined extraction fields.",
			Fields:      cleaned,
		}, nil
	}
	return SchemaDef{}, fmt.Errorf("unknown schema %q", id)
}

func AllBuiltinSchemas() []SchemaDef {
	order := []SchemaID{
		SchemaCRMLead,
		SchemaSupportEscalation,
		SchemaVendorQuote,
		SchemaCandidateIntake,
	}
	out := make([]SchemaDef, 0, len(order))
	for _, id := range order {
		out = append(out, BuiltinSchemas[id])
	}
	return out
}
