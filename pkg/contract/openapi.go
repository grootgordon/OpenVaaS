package contract

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/grootgordon/OpenVaaS/pkg/openapi"
)

// OpenAPI renders the contract as an OpenAPI 3.0 document.
//
// Actions also accept POST /{Action} with the same signed form as POST /.
// Both routes use the canonical signing path /. The `x-openvaas-*`
// extensions carry what the binding needs: the action name, the version
// and the identity level. Parameters are form fields; a nested object or
// an array is sent flattened (`Input.Bucket`, `Outputs.1.OutputObject`)
// or as a JSON string.
func OpenAPI(doc *Document) ([]byte, error) {
	names := doc.Names()
	schemas := map[string]any{
		"Error": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"RequestId": map[string]any{"type": "string"},
				"Code":      map[string]any{"type": "string"},
				"Message":   map[string]any{"type": "string"},
			},
			"required": []string{"RequestId", "Code", "Message"},
		},
	}
	for _, name := range doc.SortedTypes() {
		schemas[names.Type(name)] = schemaOf(doc, names, doc.Types[name], map[string]bool{})
	}
	paths := map[string]any{}
	for _, a := range doc.Actions {
		req := map[string]any{"type": "object", "properties": map[string]any{}}
		props := req["properties"].(map[string]any)
		for _, name := range commonParams {
			props[name.name] = map[string]any{"type": "string", "description": name.doc}
		}
		props["Action"].(map[string]any)["enum"] = []string{a.Name}
		props["Version"].(map[string]any)["default"] = a.Version
		requiredParams := []string{"Action", "AccessKeyId", "Signature", "SignatureNonce", "Timestamp"}
		for _, f := range a.Request {
			props[f.Name] = paramSchema(doc, names, f)
			if f.Required {
				requiredParams = append(requiredParams, f.Name)
			}
		}
		req["required"] = requiredParams
		resp := map[string]any{"type": "object", "properties": map[string]any{
			"RequestId": map[string]any{"type": "string", "description": "The request id, also sent as the X-Request-Id header."},
		}}
		rprops := resp["properties"].(map[string]any)
		required := []string{"RequestId"}
		for _, f := range a.Response {
			field := schemaOf(doc, names, f.Type, map[string]bool{})
			if f.Doc != "" {
				field["description"] = f.Doc
			}
			rprops[f.Name] = field
			if f.Required && f.Name != "RequestId" {
				required = append(required, f.Name)
			}
		}
		resp["required"] = required
		op := map[string]any{
			"operationId":             a.Name,
			"summary":                 a.Doc,
			"tags":                    []string{tagOf(a.Name)},
			"x-openvaas-action":       a.Name,
			"x-openvaas-scope":        openapi.ScopeOfAction(a.Name),
			"x-openvaas-signing-path": "/",
			"x-openvaas-version":      a.Version,
			"x-openvaas-auth":         a.Auth,
			"requestBody": map[string]any{
				"required": true,
				"content":  map[string]any{"application/x-www-form-urlencoded": map[string]any{"schema": req}},
			},
			"responses": map[string]any{
				"200": map[string]any{
					"description": "The action's result.",
					"content":     map[string]any{"application/json": map[string]any{"schema": resp}},
				},
				"default": map[string]any{
					"description": "An error: the standard error envelope with the HTTP status set accordingly (429 carries Retry-After).",
					"content":     map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}},
				},
			},
		}
		if a.Auth != "none" {
			op["security"] = []map[string][]string{{"openvaas": {}}}
		}
		paths["/"+a.Name] = map[string]any{"post": op}
	}
	out := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       doc.Service + " OpenAPI",
			"version":     doc.Version,
			"description": "POST a V1-signed form to / or /{Action}. Both routes use / in the string to sign. Keep the Action field in the form and send Signature only once. Generated from Go contract types by openvaas-apidoc.",
		},
		"servers": []map[string]string{{"url": "https://" + strings.ToLower(doc.Service) + ".example.com", "description": "Set the service endpoint before use."}},
		"paths":   paths,
		"components": map[string]any{
			"schemas": schemas,
			"securitySchemes": map[string]any{
				"openvaas": map[string]any{
					"type": "apiKey", "in": "query", "name": "Signature",
					"description": "Alibaba Cloud style V1 signature: HMAC-SHA1 over the sorted, percent-encoded parameters with the access key secret.",
				},
			},
		},
		"security": []map[string][]string{{"openvaas": {}}},
	}
	if doc.Service == "Identity" || doc.Service == "Admin" {
		out["servers"] = []map[string]string{{"url": "https://mps.example.com"}, {"url": "https://vod.example.com"}}
	}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

type commonParam struct{ name, doc string }

var commonParams = []commonParam{
	{"Action", "The action name."},
	{"Version", "The API version."},
	{"Format", "JSON."},
	{"AccessKeyId", "The caller's access key id."},
	{"SignatureMethod", "HMAC-SHA1."},
	{"SignatureVersion", "1.0."},
	{"SignatureNonce", "A random string, unique within 15 minutes."},
	{"Timestamp", "UTC, RFC3339 (yyyy-MM-ddTHH:mm:ssZ); 15 minutes of skew are tolerated."},
	{"Signature", "V1 signature over the form parameters using the canonical path /, including when calling /{Action}."},
}

// paramSchema is the schema of one request field, with the
// wire note for structured values.
func paramSchema(doc *Document, names *Names, f Field) map[string]any {
	s := schemaOf(doc, names, f.Type, map[string]bool{})
	notes := []string{}
	if f.Doc != "" {
		notes = append(notes, f.Doc)
	}
	switch {
	case f.Wire == "indexed":
		notes = append(notes, "Sent as "+f.Name+".1, "+f.Name+".2, ... or as one comma separated value.")
	case f.Type.Kind == "object":
		notes = append(notes, "Sent as flattened form fields ("+f.Name+".Field) or as a JSON string.")
	case f.Type.Kind == "array":
		notes = append(notes, "Sent as flattened form fields ("+f.Name+".1.Field) or as a JSON string.")
	}
	if len(notes) > 0 {
		s["description"] = strings.Join(notes, " ")
	}
	return s
}

func schemaOf(doc *Document, names *Names, t Type, seen map[string]bool) map[string]any {
	if t.Ref {
		return map[string]any{"$ref": "#/components/schemas/" + names.Type(t.Name)}
	}
	s := map[string]any{}
	switch t.Kind {
	case "string":
		s["type"] = "string"
	case "int":
		s["type"], s["format"] = "integer", "int64"
	case "number":
		s["type"] = "number"
	case "bool":
		s["type"] = "boolean"
	case "time":
		s["type"], s["format"] = "string", "date-time"
		s["description"] = "yyyy-MM-ddTHH:mm:ssZ (UTC)."
	case "flexint":
		s["oneOf"] = []map[string]any{{"type": "integer", "format": "int64"}, {"type": "string"}}
	case "array":
		s["type"] = "array"
		if t.Item != nil {
			s["items"] = schemaOf(doc, names, *t.Item, seen)
		}
	case "map":
		s["type"] = "object"
		if t.Item != nil {
			s["additionalProperties"] = schemaOf(doc, names, *t.Item, seen)
		}
	case "object":
		s["type"] = "object"
		if t.Name != "" && seen[t.Name] {
			return map[string]any{"$ref": "#/components/schemas/" + names.Type(t.Name)}
		}
		if t.Name != "" {
			seen[t.Name] = true
			defer delete(seen, t.Name)
		}
		props := map[string]any{}
		var required []string
		for _, f := range t.Fields {
			fs := schemaOf(doc, names, f.Type, seen)
			if f.Doc != "" {
				if d, ok := fs["description"].(string); ok && d != "" {
					fs["description"] = f.Doc + " " + d
				} else {
					fs["description"] = f.Doc
				}
			}
			props[f.Name] = fs
			if f.Required {
				required = append(required, f.Name)
			}
		}
		s["properties"] = props
		if len(required) > 0 {
			sort.Strings(required)
			s["required"] = required
		}
	default:
		// any: no constraint
	}
	if t.Nullable {
		s["nullable"] = true
	}
	return s
}

func tagOf(action string) string {
	switch {
	case strings.Contains(action, "Upload"):
		return "Uploads"
	case strings.Contains(action, "Video"), strings.Contains(action, "Play"):
		return "Videos"
	case strings.Contains(action, "Workflow"):
		return "Workflows"
	case strings.Contains(action, "Template"):
		return "Templates"
	case strings.Contains(action, "Pipeline"):
		return "Pipelines"
	case strings.Contains(action, "Bucket"):
		return "Buckets"
	case strings.Contains(action, "Job"):
		return "Jobs"
	}
	return "Other"
}
