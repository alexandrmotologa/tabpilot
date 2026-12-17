package ai

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alexandrmotologa/tabpilot/backend/internal/schemas"
)

func TestDeterministicExtractCRMLead(t *testing.T) {
	ext := NewExtractor(Config{Provider: "none"})
	resp, err := ext.Extract(context.Background(), schemas.ExtractRequest{
		SchemaID: schemas.SchemaCRMLead,
		Snapshot: schemas.DOMSnapshot{
			URL:   "https://app.example.test/contacts/elena",
			Title: "Elena Vance | Northstar Logistics",
			Chunks: []schemas.DOMChunk{
				{Index: 0, Tag: "h1", Selector: "h1", Text: "Elena Vance"},
				{Index: 1, Tag: "div", Selector: ".role", Label: "Role", Text: "VP of Revenue Operations"},
				{Index: 2, Tag: "div", Selector: ".company", Label: "Company", Text: "Northstar Logistics"},
				{Index: 3, Tag: "a", Selector: "a.mail", Text: "elena.vance@northstar.example", Href: "mailto:elena.vance@northstar.example"},
				{Index: 4, Tag: "a", Selector: "a.tel", Text: "+1 415 555 0192", Href: "tel:+14155550192"},
				{Index: 5, Tag: "p", Selector: "p.intent", Text: "Looking to automate 45 sales seats before Q3 renewal."},
			},
		},
	})
	if err != nil {
		t.Fatalf("extract failed: %v", err)
	}
	if resp.Mode != "deterministic" {
		t.Fatalf("expected deterministic mode, got %q", resp.Mode)
	}
	if resp.Fields["fullName"] != "Elena Vance" {
		t.Fatalf("expected fullName Elena Vance, got %q", resp.Fields["fullName"])
	}
	if resp.Fields["email"] != "elena.vance@northstar.example" {
		t.Fatalf("expected email, got %q", resp.Fields["email"])
	}
	if resp.Evidence["email"].Selector != "a.mail" {
		t.Fatalf("expected selector a.mail, got %q", resp.Evidence["email"].Selector)
	}
	if len(resp.NeedsHumanInput) != 0 {
		t.Fatalf("expected no NeedsHumanInput, got %v", resp.NeedsHumanInput)
	}
}

func TestVerbatimAnchorClearsHallucinations(t *testing.T) {
	schemaDef, _ := schemas.ResolveSchema(schemas.SchemaVendorQuote, nil)
	snap := schemas.DOMSnapshot{
		URL:     "https://vendor.example.test/q/1",
		Title:   "Quote 100",
		RawText: "Vendor: Acme Valves\nSKU: VLV-900\nUnit Price: $148.50",
		Chunks: []schemas.DOMChunk{
			{Index: 0, Tag: "td", Selector: "#price", Text: "$148.50"},
		},
	}

	resp := schemas.ExtractResponse{
		SchemaID: schemas.SchemaVendorQuote,
		Mode:     "llm+verbatim",
		Fields: map[string]string{
			"vendorName":   "Acme Valves",
			"skuOrService": "VLV-900",
			"unitPrice":    "$999.00", // hallucinated price not in snapshot
		},
		Evidence: map[string]schemas.FieldEvidence{},
	}

	EnforceVerbatimAnchor(schemaDef, snap, &resp)

	if resp.Fields["unitPrice"] != "" {
		t.Fatalf("expected hallucinated unitPrice to be cleared, got %q", resp.Fields["unitPrice"])
	}
	if resp.Evidence["unitPrice"].Status != "NEEDS_HUMAN_INPUT" {
		t.Fatalf("expected NEEDS_HUMAN_INPUT status, got %q", resp.Evidence["unitPrice"].Status)
	}
	if len(resp.NeedsHumanInput) != 1 || resp.NeedsHumanInput[0] != "unitPrice" {
		t.Fatalf("expected unitPrice in NeedsHumanInput, got %v", resp.NeedsHumanInput)
	}
}

func TestTruncateUTF8PreservesValidRunes(t *testing.T) {
	// '€' is 3 bytes in UTF-8; 29999 'a' + '€' spans bytes 29999..30002.
	raw := strings.Repeat("a", 29999) + "€" + "tail"
	truncated, ok := truncateUTF8(raw, 30000)
	if !ok {
		t.Fatal("expected truncation")
	}
	if !utf8.ValidString(truncated) {
		t.Fatal("expected truncated string to remain valid UTF-8")
	}
	if len(truncated) != 29999 {
		t.Fatalf("expected cut cleanly before 3-byte rune at 29999, got %d", len(truncated))
	}
}
