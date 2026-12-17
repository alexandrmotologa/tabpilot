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
const item = $input.first().json || {};
const headers = item.headers || {};
const sigHeader = String(headers['x-tabpilot-signature'] || headers['X-TabPilot-Signature'] || '');
const ts = String(headers['x-tabpilot-timestamp'] || headers['X-TabPilot-Timestamp'] || '');

function sortKeys(val) {
  if (Array.isArray(val)) return val.map(sortKeys);
  if (val && typeof val === 'object') {
    const out = {};
    for (const k of Object.keys(val).sort()) {
      out[k] = sortKeys(val[k]);
    }
    return out;
  }
  return val;
}

if (!sigHeader.startsWith('sha256=') || !ts) {
  throw new Error('Missing X-TabPilot-Signature or X-TabPilot-Timestamp header');
}

const canonicalBody = typeof item.rawBody === 'string'
  ? item.rawBody
  : JSON.stringify(sortKeys(item.body || {}));
const expected = 'sha256=' + crypto.createHmac('sha256', secret).update(ts + '.' + canonicalBody).digest('hex');

const actualBuf = Buffer.from(sigHeader, 'utf8');
const expectedBuf = Buffer.from(expected, 'utf8');
if (actualBuf.length !== expectedBuf.length || !crypto.timingSafeEqual(actualBuf, expectedBuf)) {
  throw new Error('Invalid X-TabPilot-Signature');
}

return [{
  json: {
    ...item,
    hmacVerified: true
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
