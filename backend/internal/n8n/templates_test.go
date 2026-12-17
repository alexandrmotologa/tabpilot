package n8n

import (
	"strings"
	"testing"

	"github.com/alexandrmotologa/tabpilot/backend/internal/schemas"
)

func TestBuildWorkflowIncludesTimingSafeHMAC(t *testing.T) {
	for _, s := range schemas.AllBuiltinSchemas() {
		wf, err := BuildWorkflow(s.ID)
		if err != nil {
			t.Fatalf("BuildWorkflow(%s) failed: %v", s.ID, err)
		}
		nodes, ok := wf["nodes"].([]map[string]any)
		if !ok || len(nodes) != 3 {
			t.Fatalf("expected 3 nodes for %s", s.ID)
		}
		params := nodes[1]["parameters"].(map[string]any)
		js := params["jsCode"].(string)
		if !strings.Contains(js, "crypto.timingSafeEqual") {
			t.Fatalf("expected timingSafeEqual in HMAC node for %s", s.ID)
		}
		if !strings.Contains(js, "sortKeys") {
			t.Fatalf("expected canonical sortKeys helper in HMAC node for %s", s.ID)
		}
	}
}
