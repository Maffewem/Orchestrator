package server

// Request and response schemas for the routes automation actually uses. Routes without an entry
// are still listed by handleOpenAPI, just without bodies.

type routeDoc struct {
	Summary  string
	Request  string // a name under components.schemas
	Response string
	Status   string // success status, "200" when empty
}

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func ref(name string) map[string]any { return map[string]any{"$ref": "#/components/schemas/" + name} }
func arr(item any) map[string]any    { return map[string]any{"type": "array", "items": item} }

var (
	tInt  = map[string]any{"type": "integer"}
	tNum  = map[string]any{"type": "number"}
	tBool = map[string]any{"type": "boolean"}
)

func openAPISchemas() map[string]any {
	source := obj(map[string]any{
		"type": map[string]any{"type": "string", "enum": []string{"github", "image", "compose", "cloudflare"}},
		"repo": str("owner/name"), "branch": str(""), "image": str("registry reference, for image sources"),
		"auto_deploy": tBool, "context": str("root directory in the repository"), "dockerfile": str(""),
	}, "type")
	runtime := obj(map[string]any{
		"ports": arr(str("Docker port mapping such as 8080:80")), "env": arr(str("KEY=value lines; # comments are kept")),
		"restart": str("no, always, unless-stopped or on-failure"), "memory_mb": tInt, "cpus": tNum,
		"command": arr(str("")), "volumes": arr(str("named volumes only, unless an administrator calls")),
	})
	return map[string]any{
		"Error":        obj(map[string]any{"error": str("what went wrong")}, "error"),
		"Source":       source,
		"Runtime":      runtime,
		"ProjectInput": obj(map[string]any{"name": str("lowercase letters, digits and dashes"), "device_id": str("ignored for workspaces, which always use their own device"), "source": ref("Source"), "runtime": ref("Runtime")}, "name", "source"),
		"Project": obj(map[string]any{"id": str(""), "name": str(""), "device_id": str(""), "source": ref("Source"), "runtime": ref("Runtime"),
			"created_at": map[string]any{"type": "string", "format": "date-time"}}),
		"Deployment": obj(map[string]any{"id": str(""), "project_id": str(""), "status": str("queued, running, success or failed"), "trigger": str(""), "error": str("")}),
		"EnvVar":     obj(map[string]any{"name": str(""), "value": str("empty for viewers")}),
		"EnvList":    obj(map[string]any{"vars": arr(ref("EnvVar")), "masked": tBool}),
		"EnvChange": obj(map[string]any{"set": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "variables to add or replace"},
			"unset": arr(str("variable names to remove")), "redeploy": tBool}),
		"WorkspaceInput": obj(map[string]any{
			"name": str(""), "device_id": str(""), "credential_kind": map[string]any{"type": "string", "enum": []string{"api_key", "oauth_token"}},
			"credential": str("stored encrypted; never shown again"), "mode": map[string]any{"type": "string", "enum": []string{"api", "proxy", "dind", "sock"}},
			"proxy_writes": tBool, "confirm_root": tBool, "cpus": tNum, "memory_mb": tInt,
		}, "name", "device_id", "credential_kind", "credential"),
		"Workspace": obj(map[string]any{"id": str(""), "name": str(""), "device_id": str(""), "project_id": str(""), "state": str(""), "projects": tInt, "pending_approvals": tInt}),
		"WorkspaceSelf": obj(map[string]any{"name": str(""), "device_id": str(""), "device_name": str(""), "mode": str(""), "projects": tInt,
			"can": arr(str("")), "cannot": arr(str(""))}),
		"ApprovalRequest":  obj(map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"project.create"}}, "payload": ref("ProjectInput")}, "kind", "payload"),
		"Approval":         obj(map[string]any{"id": str(""), "kind": str(""), "summary": str(""), "status": str("pending, approved, denied or failed"), "result": str("")}),
		"ApprovalDecision": obj(map[string]any{"decision": map[string]any{"type": "string", "enum": []string{"approve", "deny"}}}, "decision"),
	}
}

var routeDocs = map[string]routeDoc{
	"POST /api/projects":                           {"Create a project", "ProjectInput", "Project", "201"},
	"GET /api/projects/{id}":                       {"Get a project", "", "Project", ""},
	"POST /api/projects/{id}/deployments":          {"Start a deployment", "", "Deployment", "202"},
	"GET /api/projects/{id}/env":                   {"List environment variables", "", "EnvList", ""},
	"PUT /api/projects/{id}/env":                   {"Set or remove environment variables", "EnvChange", "", ""},
	"GET /api/deployments/{id}":                    {"Get a deployment, with its steps and log", "", "Deployment", ""},
	"GET /api/workspace/self":                      {"Describe the calling AI workspace and its limits", "", "WorkspaceSelf", ""},
	"GET /api/workspace/projects":                  {"List projects the workspace created", "", "Project", ""},
	"POST /api/workspace/projects":                 {"Create a project on the workspace's device", "ProjectInput", "Project", "201"},
	"GET /api/workspace/approvals":                 {"List the workspace's approval requests", "", "Approval", ""},
	"POST /api/workspace/approvals":                {"Ask an administrator to approve host-level options", "ApprovalRequest", "Approval", "202"},
	"GET /api/ai-workspaces":                       {"List AI workspaces", "", "Workspace", ""},
	"POST /api/ai-workspaces":                      {"Create an AI workspace", "WorkspaceInput", "Workspace", "201"},
	"POST /api/ai-workspaces/{id}/approvals/{aid}": {"Approve or deny a workspace's request", "ApprovalDecision", "Approval", ""},
}

// applyRouteDoc adds the summary, request body and response schema of a documented route to op.
func applyRouteDoc(op map[string]any, pattern string) {
	d, ok := routeDocs[pattern]
	if !ok {
		return
	}
	op["summary"] = d.Summary
	if d.Request != "" {
		op["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": ref(d.Request)}}}
	}
	status := d.Status
	if status == "" {
		status = "200"
	}
	resp := map[string]any{"description": "Success"}
	if d.Response != "" {
		var schema any = ref(d.Response)
		if pattern == "GET /api/workspace/projects" || pattern == "GET /api/workspace/approvals" || pattern == "GET /api/ai-workspaces" {
			schema = arr(schema)
		}
		resp["content"] = map[string]any{"application/json": map[string]any{"schema": schema}}
	}
	responses := op["responses"].(map[string]any)
	delete(responses, "200")
	responses[status] = resp
	responses["default"] = map[string]any{"description": "Error", "content": map[string]any{"application/json": map[string]any{"schema": ref("Error")}}}
}
