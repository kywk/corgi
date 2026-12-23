package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The baseline is the released v1 contract. A release adds to it. Nothing in
// it changes or disappears.
func TestContractKeepsTheBaseline(t *testing.T) {
	var before, after object
	readJSON(t, "baseline/openapi-v1.json", &before)
	readJSON(t, "openapi-v1.json", &after)
	for _, problem := range breaking(before, after) {
		t.Errorf("breaks v1 consumers: %s", problem)
	}
}

// Flyway refuses a released migration whose checksum changed. Add a new
// version instead of editing one that is listed here.
func TestReleasedMigrationsAreFrozen(t *testing.T) {
	raw, err := os.ReadFile("baseline/migrations.sha256")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) == 0 || !strings.HasSuffix(lines[0], "V1__baseline.sql") {
		t.Fatalf("baseline lists %q", lines)
	}
	for _, line := range lines {
		want, name, _ := strings.Cut(line, "  ")
		body, err := os.ReadFile(filepath.Join("../db/migrations", name))
		if err != nil {
			t.Error(err)
			continue
		}
		if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != want {
			t.Errorf("%s is released and must not change, add a new version", name)
		}
	}
}

func TestBreakingChangesAreFound(t *testing.T) {
	var base object
	readJSON(t, "openapi-v1.json", &base)
	schemas := func(d object, name string) object { return child(child(child(d, "components"), "schemas"), name) }
	operation := func(d object, path, method string) object { return child(child(child(d, "paths"), path), method) }
	const agents = "/v1/projects/{projectIdOrSlug}/agents"
	for name, change := range map[string]struct {
		edit   func(object)
		breaks bool
	}{
		"remove an operation":     {func(d object) { delete(child(child(d, "paths"), agents), "get") }, true},
		"rename an operation":     {func(d object) { operation(d, agents, "get")["operationId"] = "listAgents" }, true},
		"remove a response field": {func(d object) { delete(child(schemas(d, "PublishedAgent"), "properties"), "mcpUrl") }, true},
		"stop promising a field":  {func(d object) { schemas(d, "PublishedAgent")["required"] = []any{"alias"} }, true},
		"require a request field": {func(d object) { schemas(d, "PutWorkspaceMember")["required"] = []any{"role", "projects"} }, true},
		"remove a request field":  {func(d object) { delete(child(schemas(d, "PutWorkspaceMember"), "properties"), "projects") }, true},
		"shorten a request list": {func(d object) {
			child(child(schemas(d, "UpdateUpstreamAgentRequest"), "properties"), "resources")["maxItems"] = 8.0
		}, true},
		"drop a role":                {func(d object) { schemas(d, "WorkspaceRole")["enum"] = []any{"superadmin"} }, true},
		"change the type of a field": {func(d object) { schemas(d, "LoginName")["type"] = "integer" }, true},
		"require a parameter":        {func(d object) { require(operation(d, agents, "get")) }, true},
		"answer with another status": {func(d object) { rename(child(operation(d, agents, "get"), "responses"), "200", "203") }, true},
		"add an operation":           {func(d object) { child(d, "paths")["/v1/new"] = object{"get": object{"operationId": "new"}} }, false},
		"add a response field":       {func(d object) { child(schemas(d, "PublishedAgent"), "properties")["extra"] = object{"type": "string"} }, false},
		"add an optional field": {func(d object) {
			child(schemas(d, "PutWorkspaceMember"), "properties")["note"] = object{"type": "string"}
		}, false},
		"promise another field":       {func(d object) { s := schemas(d, "AdminUser"); s["required"] = append(s["required"].([]any), "extra") }, false},
		"document an operation again": {func(d object) { operation(d, agents, "get")["description"] = "new text" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			next := clone(base)
			change.edit(next)
			if found := breaking(base, next); (len(found) > 0) != change.breaks {
				t.Fatalf("found %q", found)
			}
		})
	}
}

func require(op object) {
	op["parameters"] = append(op["parameters"].([]any), object{"name": "region", "in": "query", "required": true, "schema": object{"type": "string"}})
}

func rename(o object, from, to string) {
	o[to] = o[from]
	delete(o, from)
}
