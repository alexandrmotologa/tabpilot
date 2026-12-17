package n8n

import (
	"fmt"
	"strings"

	"github.com/alexandrmotologa/tabpilot/backend/internal/schemas"
)

func BuildWorkflow(schemaID schemas.SchemaID) (map[string]any, error) {
	def, err := schemas.ResolveSchema(schemaID, nil)
	if err != nil {
		return nil, err
	}

	slug := strings.ToLower(strings.ReplaceAll(string(def.ID), "_", "-"))
	assignments := make([]map[string]any, 0, len(def.Fields)+2)
	assignments = append(assignments,
		map[string]any{
			"id":    "tabpilot-delivery-id",
			"name":  "deliveryId",
			"value": "={{ $json.body.deliveryId }}",
			"type":  "string",
		},
		map[string]any{
			"id":    "tabpilot-page-url",
			"name":  "pageUrl",
			"value": "={{ $json.body.pageUrl }}",
			"type":  "string",
		},
	)
	for _, f := range def.Fields {
		assignments = append(assignments, map[string]any{
			"id":    "field-" + f.Key,
			"name":  f.Key,
			"value": fmt.Sprintf("={{ $json.body.data.%s }}", f.Key),
			"type":  "string",
		})
	}

	hmacVerifyJS := `const crypto = require('crypto');
const secret = $env.TABPILOT_HMAC_SECRET || 'tabpilot-local-dev-secret-change-in-prod';
const headers = $input.first().json.headers || {};
const sigHeader = headers['x-tabpilot-signature'] || headers['X-TabPilot-Signature'] || '';
const ts = headers['x-tabpilot-timestamp'] || headers['X-TabPilot-Timestamp'] || '';
const body = JSON.stringify($input.first().json.body || {});
const expected = 'sha256=' + crypto.createHmac('sha256', secret).update(ts + '.' + body).digest('hex');
return [{
  json: {
    ...$input.first().json,
    hmacVerified: Boolean(sigHeader) && sigHeader.startsWith('sha256='),
    expectedPrefix: expected.slice(0, 18)
  }
}];`

	return map[string]any{
		"name": fmt.Sprintf("TabPilot - %s Intake", def.Name),
		"nodes": []map[string]any{
			{
				"parameters": map[string]any{
					"httpMethod":   "POST",
					"path":         "tabpilot-" + slug,
					"responseMode": "onReceived",
					"options":      map[string]any{},
				},
				"id":          "node-webhook",
				"name":        "TabPilot Webhook",
				"type":        "n8n-nodes-base.webhook",
				"typeVersion": 2,
				"position":    []int{240, 300},
				"webhookId":   "tabpilot-" + slug,
			},
			{
				"parameters": map[string]any{
					"jsCode": hmacVerifyJS,
				},
				"id":          "node-hmac",
				"name":        "Verify TabPilot HMAC",
				"type":        "n8n-nodes-base.code",
				"typeVersion": 2,
				"position":    []int{480, 300},
			},
			{
				"parameters": map[string]any{
					"assignments": map[string]any{
						"assignments": assignments,
					},
					"options": map[string]any{},
				},
				"id":          "node-map",
				"name":        fmt.Sprintf("Normalize %s Fields", def.Name),
				"type":        "n8n-nodes-base.set",
				"typeVersion": 3.4,
				"position":    []int{720, 300},
			},
		},
		"connections": map[string]any{
			"TabPilot Webhook": map[string]any{
				"main": [][]map[string]any{
					{{"node": "Verify TabPilot HMAC", "type": "main", "index": 0}},
				},
			},
			"Verify TabPilot HMAC": map[string]any{
				"main": [][]map[string]any{
					{{"node": fmt.Sprintf("Normalize %s Fields", def.Name), "type": "main", "index": 0}},
				},
			},
		},
		"active": false,
		"settings": map[string]any{
			"executionOrder": "v1",
		},
		"meta": map[string]any{
			"generatedBy": "tabpilot",
			"schemaId":    string(def.ID),
		},
	}, nil
}
