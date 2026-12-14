package server

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/rontech/booking-platform-poc/backend/internal/app"
	"github.com/rontech/booking-platform-poc/backend/internal/auth"
	"github.com/rontech/booking-platform-poc/backend/internal/modules/billing"
)

var httpMethods = map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true, "head": true, "options": true}

func loadSpec(t *testing.T) map[string]any {
	t.Helper()
	path := filepath.Join("..", "..", "..", "api", "openapi.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse openapi.yaml: %v", err)
	}
	if v, _ := doc["openapi"].(string); !strings.HasPrefix(v, "3.") {
		t.Fatalf("unexpected openapi version %q", v)
	}
	return doc
}

func specOperations(t *testing.T, doc map[string]any) map[string]map[string]any {
	t.Helper()
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatal("spec has no paths")
	}
	ops := map[string]map[string]any{}
	for p, item := range paths {
		m, _ := item.(map[string]any)
		for method, op := range m {
			if !httpMethods[method] {
				continue
			}
			o, _ := op.(map[string]any)
			ops[strings.ToUpper(method)+" "+p] = o
		}
	}
	return ops
}

var ginParam = regexp.MustCompile(`:([A-Za-z0-9_]+)`)

// TestContractMatchesRouter requires every registered route to be documented in api/openapi.yaml
// and every documented operation to be served.
func TestContractMatchesRouter(t *testing.T) {
	ops := specOperations(t, loadSpec(t))

	// Registering routes needs no live dependencies; handlers are never invoked here.
	r := New(app.Deps{Auth: &auth.Authenticator{}}, &billing.Payments{})
	routes := map[string]bool{}
	for _, rt := range r.Routes() {
		routes[rt.Method+" "+ginParam.ReplaceAllString(rt.Path, "{$1}")] = true
	}

	var missing, stale []string
	for k := range routes {
		if _, ok := ops[k]; !ok {
			missing = append(missing, k)
		}
	}
	for k := range ops {
		if !routes[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("routes not documented in api/openapi.yaml:\n  %s", strings.Join(missing, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("documented operations without a route:\n  %s", strings.Join(stale, "\n  "))
	}
	t.Logf("%d routes, %d documented operations", len(routes), len(ops))
}

func pathParams(doc map[string]any, params any, into map[string]bool, t *testing.T, at string) {
	list, _ := params.([]any)
	for _, x := range list {
		m, _ := x.(map[string]any)
		if ref, ok := m["$ref"].(string); ok {
			c := resolve(doc, ref)
			if c == nil {
				t.Errorf("%s: unresolved parameter %s", at, ref)
				continue
			}
			m = c
		}
		if m["in"] == "path" {
			name, _ := m["name"].(string)
			into[name] = true
		}
	}
}

// TestContractOperationsWellFormed checks unique operation IDs, declared path parameters, and a
// 2xx response on every operation.
func TestContractOperationsWellFormed(t *testing.T) {
	doc := loadSpec(t)
	paths := doc["paths"].(map[string]any)
	seen := map[string]string{}
	placeholder := regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)
	for p, item := range paths {
		pi := item.(map[string]any)
		for method, op := range pi {
			if !httpMethods[method] {
				continue
			}
			o := op.(map[string]any)
			key := strings.ToUpper(method) + " " + p
			id, _ := o["operationId"].(string)
			if id == "" {
				t.Errorf("%s: missing operationId", key)
			} else if prev, dup := seen[id]; dup {
				t.Errorf("%s: operationId %q also used by %s", key, id, prev)
			} else {
				seen[id] = key
			}
			declared := map[string]bool{}
			pathParams(doc, pi["parameters"], declared, t, key)
			pathParams(doc, o["parameters"], declared, t, key)
			for _, mm := range placeholder.FindAllStringSubmatch(p, -1) {
				if !declared[mm[1]] {
					t.Errorf("%s: path parameter {%s} not declared", key, mm[1])
				}
			}
			responses, _ := o["responses"].(map[string]any)
			has2xx := false
			for code := range responses {
				if strings.HasPrefix(code, "2") {
					has2xx = true
				}
			}
			if !has2xx {
				t.Errorf("%s: no 2xx response", key)
			}
		}
	}
}

// TestContractRefsResolve checks that every $ref points at an existing component.
func TestContractRefsResolve(t *testing.T) {
	doc := loadSpec(t)
	count := 0
	var walk func(v any, at string)
	walk = func(v any, at string) {
		switch x := v.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				count++
				if resolve(doc, ref) == nil {
					t.Errorf("%s: unresolved $ref %s", at, ref)
				}
			}
			for k, c := range x {
				walk(c, at+"/"+k)
			}
		case []any:
			for i, c := range x {
				walk(c, at+"/"+strconv.Itoa(i))
			}
		}
	}
	walk(doc, "#")
	if count == 0 {
		t.Fatal("no $refs found")
	}
}

// TestContractNoNullValues catches YAML mistakes such as unquoted commas in flow mappings, which
// silently turn sentence fragments into keys with null values.
func TestContractNoNullValues(t *testing.T) {
	doc := loadSpec(t)
	var walk func(v any, at string)
	walk = func(v any, at string) {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if c == nil {
					t.Errorf("%s/%s: null value", at, k)
				}
				walk(c, at+"/"+k)
			}
		case []any:
			for i, c := range x {
				if c == nil {
					t.Errorf("%s/%d: null value", at, i)
				}
				walk(c, at+"/"+strconv.Itoa(i))
			}
		}
	}
	walk(doc, "#")
}

func resolve(doc map[string]any, ref string) map[string]any {
	if !strings.HasPrefix(ref, "#/") {
		return nil
	}
	var cur any = doc
	for _, part := range strings.Split(ref[2:], "/") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		if cur, ok = m[strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")]; !ok {
			return nil
		}
	}
	out, _ := cur.(map[string]any)
	return out
}
