package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alexandrmotologa/tabpilot/backend/internal/schemas"
	"github.com/alexandrmotologa/tabpilot/backend/internal/security"
)

var (
	emailRe    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	phoneRe    = regexp.MustCompile(`(?:\+?\d{1,3}[\s.\-]?)?(?:\(?\d{2,4}\)?[\s.\-]?)\d{3,4}[\s.\-]?\d{3,4}`)
	urlRe      = regexp.MustCompile(`https?://[^\s"'<>()]+`)
	currencyRe = regexp.MustCompile(`(?:[$€£¥]|USD|EUR|GBP|RON|CAD|AUD)\s*\d[\d,]*(?:\.\d{1,2})?|\d[\d,]*(?:\.\d{1,2})?\s*(?:USD|EUR|GBP|RON|CAD|AUD)`)
	priceNumRe = regexp.MustCompile(`\d[\d,]*(?:\.\d{1,2})?`)
	dateRe     = regexp.MustCompile(`\b(?:\d{4}-\d{2}-\d{2}|(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)[a-z]*\s+\d{1,2},?\s+\d{4}|\d{1,2}/\d{1,2}/\d{4})\b`)
	ticketRe   = regexp.MustCompile(`\b(?:INC|TKT|ORD|CASE|REQ|SUP|QUOTE|QT|PO)[-#]?\d{3,8}\b`)
	yearsRe    = regexp.MustCompile(`\b(\d{1,2}\+?)\s*(?:years?|yrs?)\b`)
)

type Config struct {
	Provider     string
	GeminiKey    string
	OpenAIKey    string
	AnthropicKey string
	RateLimiter  *security.RateLimiter
	HTTPClient   *http.Client
}

func ConfigFromEnv(rl *security.RateLimiter) Config {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("TABPILOT_LLM_PROVIDER")))
	if provider == "" {
		provider = "auto"
	}
	return Config{
		Provider:     provider,
		GeminiKey:    strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		OpenAIKey:    strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		AnthropicKey: strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")),
		RateLimiter:  rl,
		HTTPClient:   &http.Client{Timeout: 18 * time.Second},
	}
}

type Extractor struct {
	cfg Config
}

func NewExtractor(cfg Config) *Extractor {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 18 * time.Second}
	}
	return &Extractor{cfg: cfg}
}

// Extract runs structured extraction against the DOM snapshot. When an LLM key
// is configured and within rate limits, it queries the provider and merges
// evidence; otherwise (or on provider failure) it executes deterministic rules.
// All fields with Verbatim=true are checked against the captured DOM snapshot.
func (e *Extractor) Extract(ctx context.Context, req schemas.ExtractRequest) (schemas.ExtractResponse, error) {
	schemaDef, err := schemas.ResolveSchema(req.SchemaID, req.CustomFields)
	if err != nil {
		return schemas.ExtractResponse{}, err
	}

	sanitized := sanitizeSnapshot(req.Snapshot)
	detFields, detEvidence := extractDeterministic(schemaDef, sanitized)

	resp := schemas.ExtractResponse{
		SchemaID: schemaDef.ID,
		Mode:     "deterministic",
		Fields:   detFields,
		Evidence: detEvidence,
	}

	providerName, err := e.tryLLM(ctx, schemaDef, sanitized, &resp)
	if err != nil {
		resp.Warnings = append(resp.Warnings, fmt.Sprintf("LLM unavailable, using deterministic DOM extraction (%v)", err))
	} else if providerName != "" {
		resp.Mode = "llm+verbatim"
		resp.Provider = providerName
	}

	EnforceVerbatimAnchor(schemaDef, sanitized, &resp)
	return resp, nil
}

func sanitizeSnapshot(s schemas.DOMSnapshot) schemas.DOMSnapshot {
	out := s
	out.RawText = security.RedactCreditCards(s.RawText)
	if truncatedText, wasTruncated := truncateUTF8(out.RawText, 30000); wasTruncated {
		out.RawText = truncatedText
		out.Truncated = true
	}
	chunks := make([]schemas.DOMChunk, 0, len(s.Chunks))
	for _, c := range s.Chunks {
		c.Text = security.RedactCreditCards(strings.TrimSpace(c.Text))
		c.Label = strings.TrimSpace(c.Label)
		if c.Text == "" && c.Href == "" {
			continue
		}
		chunks = append(chunks, c)
	}
	out.Chunks = chunks
	return out
}

func truncateUTF8(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func (e *Extractor) selectProvider() (string, string) {
	switch e.cfg.Provider {
	case "none", "deterministic", "off":
		return "", ""
	case "gemini":
		if e.cfg.GeminiKey != "" {
			return "gemini", e.cfg.GeminiKey
		}
	case "openai":
		if e.cfg.OpenAIKey != "" {
			return "openai", e.cfg.OpenAIKey
		}
	case "anthropic":
		if e.cfg.AnthropicKey != "" {
			return "anthropic", e.cfg.AnthropicKey
		}
	default: // auto
		if e.cfg.GeminiKey != "" {
			return "gemini", e.cfg.GeminiKey
		}
		if e.cfg.OpenAIKey != "" {
			return "openai", e.cfg.OpenAIKey
		}
		if e.cfg.AnthropicKey != "" {
			return "anthropic", e.cfg.AnthropicKey
		}
	}
	return "", ""
}

func (e *Extractor) tryLLM(ctx context.Context, schemaDef schemas.SchemaDef, snap schemas.DOMSnapshot, resp *schemas.ExtractResponse) (string, error) {
	provider, key := e.selectProvider()
	if provider == "" || key == "" {
		return "", nil
	}
	if e.cfg.RateLimiter != nil && !e.cfg.RateLimiter.Allow() {
		return "", fmt.Errorf("per-minute LLM rate limit reached")
	}

	prompt := buildLLMPrompt(schemaDef, snap)
	var rawJSON string
	var err error

	switch provider {
	case "gemini":
		rawJSON, err = e.callGemini(ctx, key, prompt)
	case "openai":
		rawJSON, err = e.callOpenAI(ctx, key, prompt)
	case "anthropic":
		rawJSON, err = e.callAnthropic(ctx, key, prompt)
	}
	if err != nil {
		return "", err
	}

	parsed, err := parseLLMJSON(rawJSON)
	if err != nil {
		return "", err
	}

	for _, f := range schemaDef.Fields {
		val := strings.TrimSpace(parsed[f.Key])
		if val == "" {
			continue
		}
		resp.Fields[f.Key] = val
		quote, selector := findBestQuoteAndSelector(val, snap)
		status := "VERIFIED"
		if quote == "" && f.Verbatim {
			status = "NEEDS_HUMAN_INPUT"
		}
		resp.Evidence[f.Key] = schemas.FieldEvidence{
			Value:    val,
			Quote:    quote,
			Selector: selector,
			Status:   status,
		}
	}
	return provider, nil
}

func buildLLMPrompt(schemaDef schemas.SchemaDef, snap schemas.DOMSnapshot) string {
	var b strings.Builder
	b.WriteString("Extract structured JSON strictly from the browser page snapshot below.\n")
	b.WriteString("Rules:\n")
	b.WriteString("1. Return ONLY a flat JSON object with the exact requested keys.\n")
	b.WriteString("2. Never invent emails, phone numbers, URLs, or currency amounts. Leave unknown values as \"\".\n\n")
	b.WriteString("Schema: " + string(schemaDef.ID) + "\nFields:\n")
	for _, f := range schemaDef.Fields {
		b.WriteString(fmt.Sprintf("- %s (%s, kind=%s)\n", f.Key, f.Label, f.Kind))
	}
	b.WriteString("\nPage URL: " + snap.URL + "\nPage Title: " + snap.Title + "\n\nChunks:\n")
	limit := len(snap.Chunks)
	if limit > 80 {
		limit = 80
	}
	for i := 0; i < limit; i++ {
		c := snap.Chunks[i]
		b.WriteString(fmt.Sprintf("[%d] <%s>", i, c.Tag))
		if c.Label != "" {
			b.WriteString(" label=" + c.Label)
		}
		if c.Href != "" {
			b.WriteString(" href=" + c.Href)
		}
		b.WriteString(": " + c.Text + "\n")
	}
	if len(snap.Chunks) == 0 && snap.RawText != "" {
		b.WriteString(snap.RawText)
	}
	return b.String()
}

func parseLLMJSON(raw string) (map[string]string, error) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)

	start := strings.Index(cleaned, "{")
	end := strings.LastIndex(cleaned, "}")
	if start >= 0 && end > start {
		cleaned = cleaned[start : end+1]
	}

	var anyMap map[string]any
	if err := json.Unmarshal([]byte(cleaned), &anyMap); err != nil {
		return nil, fmt.Errorf("invalid LLM JSON: %w", err)
	}
	out := make(map[string]string, len(anyMap))
	for k, v := range anyMap {
		if v == nil {
			continue
		}
		switch tv := v.(type) {
		case string:
			out[k] = tv
		case []any:
			parts := make([]string, 0, len(tv))
			for _, item := range tv {
				parts = append(parts, fmt.Sprint(item))
			}
			out[k] = strings.Join(parts, ", ")
		default:
			out[k] = fmt.Sprint(tv)
		}
	}
	return out, nil
}

func (e *Extractor) callGemini(ctx context.Context, key, prompt string) (string, error) {
	body := map[string]any{
		"contents": []map[string]any{
			{"parts": []map[string]string{{"text": prompt}}},
		},
		"generationConfig": map[string]any{
			"temperature":      0,
			"responseMimeType": "application/json",
		},
	}
	raw, _ := json.Marshal(body)
	endpoint := "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.0-flash:generateContent?key=" + key
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("gemini HTTP %d", resp.StatusCode)
	}
	var decoded struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&decoded); err != nil {
		return "", err
	}
	if len(decoded.Candidates) == 0 || len(decoded.Candidates[0].Content.Parts) == 0 {
		return "", fmt.Errorf("empty gemini response")
	}
	return decoded.Candidates[0].Content.Parts[0].Text, nil
}

func (e *Extractor) callOpenAI(ctx context.Context, key, prompt string) (string, error) {
	body := map[string]any{
		"model":           "gpt-4o-mini",
		"temperature":     0,
		"response_format": map[string]string{"type": "json_object"},
		"messages": []map[string]string{
			{"role": "system", "content": "Return only valid JSON matching the requested schema."},
			{"role": "user", "content": prompt},
		},
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("openai HTTP %d", resp.StatusCode)
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&decoded); err != nil {
		return "", err
	}
	if len(decoded.Choices) == 0 {
		return "", fmt.Errorf("empty openai response")
	}
	return decoded.Choices[0].Message.Content, nil
}

func (e *Extractor) callAnthropic(ctx context.Context, key, prompt string) (string, error) {
	body := map[string]any{
		"model":       "claude-3-5-haiku-latest",
		"max_tokens":  1024,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("anthropic HTTP %d", resp.StatusCode)
	}
	var decoded struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&decoded); err != nil {
		return "", err
	}
	if len(decoded.Content) == 0 {
		return "", fmt.Errorf("empty anthropic response")
	}
	return decoded.Content[0].Text, nil
}

// EnforceVerbatimAnchor ensures every verbatim-sensitive field (email, phone,
// URL, currency) matches an actual substring in the captured DOM snapshot.
// Unverified values are cleared and flagged NEEDS_HUMAN_INPUT.
func EnforceVerbatimAnchor(schemaDef schemas.SchemaDef, snap schemas.DOMSnapshot, resp *schemas.ExtractResponse) {
	corpus := buildCorpus(snap)
	needs := make([]string, 0)

	for _, f := range schemaDef.Fields {
		val := strings.TrimSpace(resp.Fields[f.Key])
		ev := resp.Evidence[f.Key]

		if val == "" {
			if f.Required {
				ev.Status = "NEEDS_HUMAN_INPUT"
				needs = append(needs, f.Key)
			} else {
				ev.Status = "EMPTY"
			}
			resp.Evidence[f.Key] = ev
			continue
		}

		if f.Verbatim && !matchesCorpus(val, f.Kind, corpus) {
			resp.Fields[f.Key] = ""
			resp.Evidence[f.Key] = schemas.FieldEvidence{
				Value:  "",
				Status: "NEEDS_HUMAN_INPUT",
			}
			needs = append(needs, f.Key)
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("Cleared unverified %s value because it was absent from page text", f.Key))
			continue
		}

		if ev.Quote == "" {
			q, sel := findBestQuoteAndSelector(val, snap)
			ev.Quote = q
			ev.Selector = sel
		}
		ev.Value = val
		ev.Status = "VERIFIED"
		resp.Evidence[f.Key] = ev
	}
	resp.NeedsHumanInput = needs
}

func buildCorpus(snap schemas.DOMSnapshot) string {
	var b strings.Builder
	b.WriteString(snap.URL)
	b.WriteByte('\n')
	b.WriteString(snap.Title)
	b.WriteByte('\n')
	b.WriteString(snap.RawText)
	b.WriteByte('\n')
	for _, c := range snap.Chunks {
		b.WriteString(c.Label)
		b.WriteByte(' ')
		b.WriteString(c.Text)
		b.WriteByte(' ')
		b.WriteString(c.Href)
		b.WriteByte('\n')
	}
	return b.String()
}

func matchesCorpus(val string, kind schemas.FieldKind, corpus string) bool {
	lowerCorpus := strings.ToLower(corpus)
	lowerVal := strings.ToLower(strings.TrimSpace(val))
	if strings.Contains(lowerCorpus, lowerVal) {
		return true
	}
	if kind == schemas.KindPhone {
		valDigits := digitsOnly(val)
		if len(valDigits) >= 7 && strings.Contains(digitsOnly(corpus), valDigits) {
			return true
		}
	}
	if kind == schemas.KindCurrency {
		num := priceNumRe.FindString(val)
		if num != "" && strings.Contains(lowerCorpus, strings.ToLower(num)) {
			return true
		}
	}
	if kind == schemas.KindURL {
		trimmed := strings.TrimRight(lowerVal, "/")
		if trimmed != "" && strings.Contains(lowerCorpus, trimmed) {
			return true
		}
	}
	return false
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func extractDeterministic(schemaDef schemas.SchemaDef, snap schemas.DOMSnapshot) (map[string]string, map[string]schemas.FieldEvidence) {
	fields := make(map[string]string, len(schemaDef.Fields))
	evidence := make(map[string]schemas.FieldEvidence, len(schemaDef.Fields))
	corpus := buildCorpus(snap)

	labeled := collectLabeledValues(snap)
	emails := findEmails(snap)
	phones := findPhones(snap)
	urls := findURLs(snap)
	currencies := findCurrencies(snap)

	for _, f := range schemaDef.Fields {
		var val, quote, selector string

		// 1. Check explicit label/key matches from DOM tables, dt/dd, form inputs, and "Key: Value" lines.
		if matched, ok := matchByAliases(f, labeled); ok {
			val, quote, selector = matched.value, matched.quote, matched.selector
		}

		// 2. Kind-specific extraction fallbacks.
		if val == "" {
			switch f.Kind {
			case schemas.KindEmail:
				if len(emails) > 0 {
					val, quote, selector = emails[0].value, emails[0].quote, emails[0].selector
				}
			case schemas.KindPhone:
				if len(phones) > 0 {
					val, quote, selector = phones[0].value, phones[0].quote, phones[0].selector
				}
			case schemas.KindURL:
				val, quote, selector = pickURLForField(f.Key, snap, urls)
			case schemas.KindCurrency:
				if len(currencies) > 0 {
					val, quote, selector = currencies[0].value, currencies[0].quote, currencies[0].selector
				}
			}
		}

		// 3. Schema-specific heuristics grounded in DOM chunks.
		if val == "" {
			val, quote, selector = heuristicByFieldKey(f.Key, snap, corpus, currencies)
		}

		val = strings.TrimSpace(val)
		fields[f.Key] = val
		if val != "" {
			if quote == "" {
				quote, selector = findBestQuoteAndSelector(val, snap)
			}
			evidence[f.Key] = schemas.FieldEvidence{
				Value:    val,
				Quote:    quote,
				Selector: selector,
				Status:   "VERIFIED",
			}
		} else {
			status := "EMPTY"
			if f.Required {
				status = "NEEDS_HUMAN_INPUT"
			}
			evidence[f.Key] = schemas.FieldEvidence{Status: status}
		}
	}
	return fields, evidence
}

type hit struct {
	value    string
	quote    string
	selector string
}

func collectLabeledValues(snap schemas.DOMSnapshot) []struct {
	label    string
	value    string
	quote    string
	selector string
} {
	var out []struct {
		label    string
		value    string
		quote    string
		selector string
	}
	for _, c := range snap.Chunks {
		if c.Label != "" && c.Text != "" {
			out = append(out, struct {
				label    string
				value    string
				quote    string
				selector string
			}{
				label:    strings.ToLower(strings.TrimSpace(c.Label)),
				value:    strings.TrimSpace(c.Text),
				quote:    c.Text,
				selector: c.Selector,
			})
		}
		for _, line := range strings.Split(c.Text, "\n") {
			idx := strings.Index(line, ":")
			if idx <= 0 || idx > 42 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(line[:idx]))
			v := strings.TrimSpace(line[idx+1:])
			if k != "" && v != "" && !strings.HasPrefix(v, "//") {
				out = append(out, struct {
					label    string
					value    string
					quote    string
					selector string
				}{
					label:    k,
					value:    v,
					quote:    strings.TrimSpace(line),
					selector: c.Selector,
				})
			}
		}
	}
	return out
}

var fieldAliases = map[string][]string{
	"fullName":        {"full name", "contact name", "lead name", "name", "contact"},
	"roleTitle":       {"role", "title", "job title", "position", "headline"},
	"company":         {"company", "organization", "org", "account", "employer"},
	"email":           {"email", "work email", "e-mail", "contact email"},
	"phone":           {"phone", "mobile", "tel", "telephone", "direct line"},
	"sourceUrl":       {"source url", "website", "company url", "linkedin", "source"},
	"intentSummary":   {"intent", "summary", "inquiry", "message", "notes", "request"},
	"customerEmail":   {"customer email", "requester", "from", "email", "customer"},
	"accountTier":     {"account tier", "tier", "plan", "subscription"},
	"severity":        {"severity", "priority", "urgency", "impact"},
	"orderOrTicketId": {"ticket id", "order id", "ticket", "order", "case id", "reference"},
	"issueSummary":    {"issue summary", "issue", "problem", "subject", "description"},
	"requestedAction": {"requested action", "action", "resolution", "next step"},
	"vendorName":      {"vendor", "supplier", "vendor name", "seller"},
	"skuOrService":    {"sku", "service", "item", "product", "line item"},
	"unitPrice":       {"unit price", "price", "rate", "cost", "amount"},
	"currency":        {"currency"},
	"incotermOrTerms": {"incoterm", "terms", "payment terms", "delivery terms"},
	"validUntil":      {"valid until", "expires", "expiration", "quote valid"},
	"candidateName":   {"candidate", "candidate name", "applicant", "name"},
	"profileUrl":      {"profile url", "linkedin", "github", "portfolio", "profile"},
	"skills":          {"skills", "tech stack", "stack", "competencies"},
	"yearsExperience": {"years experience", "experience", "tenure"},
	"location":        {"location", "city", "region", "timezone"},
	"notes":           {"notes", "summary", "bio", "highlights"},
}

func matchByAliases(f schemas.FieldSpec, labeled []struct {
	label    string
	value    string
	quote    string
	selector string
}) (hit, bool) {
	aliases := append([]string{strings.ToLower(f.Label), strings.ToLower(f.Key)}, fieldAliases[f.Key]...)
	for _, alias := range aliases {
		for _, item := range labeled {
			if item.label == alias || strings.Contains(item.label, alias) {
				val := item.value
				if f.Kind == schemas.KindEmail {
					if m := emailRe.FindString(val); m != "" {
						val = m
					}
				}
				return hit{value: val, quote: item.quote, selector: item.selector}, true
			}
		}
	}
	return hit{}, false
}

func findEmails(snap schemas.DOMSnapshot) []hit {
	var hits []hit
	seen := map[string]bool{}
	for _, c := range snap.Chunks {
		if strings.HasPrefix(strings.ToLower(c.Href), "mailto:") {
			addr := strings.TrimPrefix(c.Href, "mailto:")
			addr = strings.Split(addr, "?")[0]
			if m := emailRe.FindString(addr); m != "" && !seen[m] {
				seen[m] = true
				hits = append(hits, hit{value: m, quote: c.Text, selector: c.Selector})
			}
		}
		for _, m := range emailRe.FindAllString(c.Text, -1) {
			if !seen[m] {
				seen[m] = true
				hits = append(hits, hit{value: m, quote: c.Text, selector: c.Selector})
			}
		}
	}
	return hits
}

func findPhones(snap schemas.DOMSnapshot) []hit {
	var hits []hit
	seen := map[string]bool{}
	for _, c := range snap.Chunks {
		if strings.HasPrefix(strings.ToLower(c.Href), "tel:") {
			num := strings.TrimSpace(strings.TrimPrefix(c.Href, "tel:"))
			if len(digitsOnly(num)) >= 7 && !seen[num] {
				seen[num] = true
				hits = append(hits, hit{value: num, quote: c.Text, selector: c.Selector})
			}
		}
		for _, m := range phoneRe.FindAllString(c.Text, -1) {
			m = strings.TrimSpace(m)
			if len(digitsOnly(m)) >= 9 && !seen[m] {
				seen[m] = true
				hits = append(hits, hit{value: m, quote: c.Text, selector: c.Selector})
			}
		}
	}
	return hits
}

func findURLs(snap schemas.DOMSnapshot) []hit {
	var hits []hit
	seen := map[string]bool{}
	for _, c := range snap.Chunks {
		if strings.HasPrefix(c.Href, "http://") || strings.HasPrefix(c.Href, "https://") {
			if !seen[c.Href] {
				seen[c.Href] = true
				hits = append(hits, hit{value: c.Href, quote: c.Text, selector: c.Selector})
			}
		}
		for _, m := range urlRe.FindAllString(c.Text, -1) {
			if !seen[m] {
				seen[m] = true
				hits = append(hits, hit{value: m, quote: c.Text, selector: c.Selector})
			}
		}
	}
	return hits
}

func findCurrencies(snap schemas.DOMSnapshot) []hit {
	var hits []hit
	for _, c := range snap.Chunks {
		if m := currencyRe.FindString(c.Text); m != "" {
			hits = append(hits, hit{value: strings.TrimSpace(m), quote: c.Text, selector: c.Selector})
		}
	}
	return hits
}

func pickURLForField(key string, snap schemas.DOMSnapshot, urls []hit) (string, string, string) {
	if key == "profileUrl" {
		for _, u := range urls {
			lower := strings.ToLower(u.value)
			if strings.Contains(lower, "linkedin.com") || strings.Contains(lower, "github.com") {
				return u.value, u.quote, u.selector
			}
		}
	}
	if key == "sourceUrl" && snap.URL != "" {
		return snap.URL, snap.Title, ""
	}
	if len(urls) > 0 {
		return urls[0].value, urls[0].quote, urls[0].selector
	}
	if snap.URL != "" {
		return snap.URL, snap.Title, ""
	}
	return "", "", ""
}

func heuristicByFieldKey(key string, snap schemas.DOMSnapshot, corpus string, currencies []hit) (string, string, string) {
	switch key {
	case "fullName", "candidateName", "vendorName":
		for _, c := range snap.Chunks {
			if c.Tag == "h1" || c.Tag == "h2" {
				return c.Text, c.Text, c.Selector
			}
		}
		if snap.Title != "" {
			titlePart := strings.Split(snap.Title, "|")[0]
			return strings.TrimSpace(titlePart), snap.Title, ""
		}
	case "orderOrTicketId":
		if m := ticketRe.FindString(corpus); m != "" {
			q, sel := findBestQuoteAndSelector(m, snap)
			return m, q, sel
		}
	case "validUntil":
		if m := dateRe.FindString(corpus); m != "" {
			q, sel := findBestQuoteAndSelector(m, snap)
			return m, q, sel
		}
	case "currency":
		if len(currencies) > 0 {
			c := detectCurrencyCode(currencies[0].value)
			if c != "" {
				return c, currencies[0].quote, currencies[0].selector
			}
		}
	case "yearsExperience":
		if m := yearsRe.FindString(corpus); m != "" {
			q, sel := findBestQuoteAndSelector(m, snap)
			return m, q, sel
		}
	case "intentSummary", "issueSummary", "notes":
		for _, c := range snap.Chunks {
			if (c.Tag == "p" || c.Tag == "blockquote" || c.Tag == "article") && len(c.Text) >= 30 {
				trimmed := c.Text
				if len(trimmed) > 220 {
					trimmed = trimmed[:220] + "..."
				}
				return trimmed, c.Text, c.Selector
			}
		}
	}
	return "", "", ""
}

func detectCurrencyCode(price string) string {
	upper := strings.ToUpper(price)
	for _, code := range []string{"USD", "EUR", "GBP", "RON", "CAD", "AUD"} {
		if strings.Contains(upper, code) {
			return code
		}
	}
	switch {
	case strings.Contains(price, "$"):
		return "$"
	case strings.Contains(price, "€"):
		return "€"
	case strings.Contains(price, "£"):
		return "£"
	}
	return ""
}

func findBestQuoteAndSelector(val string, snap schemas.DOMSnapshot) (string, string) {
	needle := strings.ToLower(strings.TrimSpace(val))
	if needle == "" {
		return "", ""
	}
	for _, c := range snap.Chunks {
		if strings.Contains(strings.ToLower(c.Text), needle) || strings.Contains(strings.ToLower(c.Href), needle) {
			quote := c.Text
			if len(quote) > 180 {
				quote = quote[:180] + "..."
			}
			return quote, c.Selector
		}
	}
	return "", ""
}
