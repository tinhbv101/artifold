package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"teampages/internal/automations"
	"teampages/internal/calfeed"
	"teampages/internal/importer"
	"teampages/internal/live/form"
	"teampages/internal/webhooks"
)

const catchAll = "/api/v1/"

type specDoc struct {
	OpenAPI    string                                `json:"openapi"`
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components map[string]map[string]json.RawMessage `json:"components"`
}

type specOp struct {
	OperationID string                     `json:"operationId"`
	Summary     string                     `json:"summary"`
	Tags        []string                   `json:"tags"`
	Responses   map[string]json.RawMessage `json:"responses"`
}

var specMethods = []string{"get", "put", "post", "delete", "patch"}

func loadSpec(t *testing.T) specDoc {
	t.Helper()
	var s specDoc
	if err := json.Unmarshal(Spec, &s); err != nil {
		t.Fatalf("openapi.json: %v", err)
	}
	return s
}

func specRoutes(t *testing.T, s specDoc) []string {
	t.Helper()
	var out []string
	for path, item := range s.Paths {
		for m := range item {
			if !slices.Contains(specMethods, m) {
				if m != "parameters" {
					t.Errorf("%s: unknown key %q", path, m)
				}
				continue
			}
			out = append(out, strings.ToUpper(m)+" "+path)
		}
	}
	slices.Sort(out)
	return out
}

// registeredRoutes reads every pattern this package registers on its ServeMux.
func registeredRoutes(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, pkg := range pkgs {
		for name, f := range pkg.Files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 2 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc" {
					return true
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Errorf("%s: route pattern must be a string literal so the spec test can see it", fset.Position(call.Pos()))
					return true
				}
				p, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				if p != catchAll {
					out = append(out, p)
				}
				return true
			})
		}
	}
	slices.Sort(out)
	return out
}

func TestOpenAPISpecMatchesRouter(t *testing.T) {
	s := loadSpec(t)
	if !strings.HasPrefix(s.OpenAPI, "3.1") {
		t.Fatalf("openapi = %q", s.OpenAPI)
	}
	spec, routes := specRoutes(t, s), registeredRoutes(t)
	if len(routes) < 50 {
		t.Fatalf("found only %d routes", len(routes))
	}
	for _, r := range routes {
		if !slices.Contains(spec, r) {
			t.Errorf("route %q is not in openapi.json", r)
		}
	}
	for _, r := range spec {
		if !slices.Contains(routes, r) {
			t.Errorf("openapi.json lists %q, which the router does not register", r)
		}
	}
}

func TestOpenAPISpecRoutesResolve(t *testing.T) {
	h := newEnvWith(t, nil, func(d *Deps) {
		d.Webhooks, d.Calendar, d.Automations, d.Import = &webhooks.Service{}, &calfeed.Service{}, &automations.Service{}, &importer.Service{}
		d.Forms = &form.Service{}
	}).h
	param := regexp.MustCompile(`\{[^}]+\}`)
	for _, r := range specRoutes(t, loadSpec(t)) {
		method, path, _ := strings.Cut(r, " ")
		req := httptest.NewRequest(method, param.ReplaceAllString(path, "1"), strings.NewReader("{}"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code == http.StatusNotFound || w.Code == http.StatusMethodNotAllowed {
			t.Errorf("%s answered %d without credentials: it does not reach a registered route", r, w.Code)
		}
	}
}

func TestOpenAPISpecIsWellFormed(t *testing.T) {
	s := loadSpec(t)
	ref := regexp.MustCompile(`"\$ref":\s*"#/components/([a-zA-Z]+)/([A-Za-z0-9_]+)"`)
	for _, m := range ref.FindAllStringSubmatch(string(Spec), -1) {
		if _, ok := s.Components[m[1]][m[2]]; !ok {
			t.Errorf("dangling $ref %s/%s", m[1], m[2])
		}
	}
	ids := map[string]string{}
	pathParam := regexp.MustCompile(`\{([^}]+)\}`)
	for path, item := range s.Paths {
		for _, m := range specMethods {
			raw, ok := item[m]
			if !ok {
				continue
			}
			var op specOp
			if err := json.Unmarshal(raw, &op); err != nil {
				t.Fatalf("%s %s: %v", m, path, err)
			}
			where := strings.ToUpper(m) + " " + path
			if op.OperationID == "" || op.Summary == "" || len(op.Tags) == 0 || len(op.Responses) == 0 {
				t.Errorf("%s needs operationId, summary, tags and responses", where)
			}
			if prev, dup := ids[op.OperationID]; dup {
				t.Errorf("operationId %q used by %s and %s", op.OperationID, prev, where)
			}
			ids[op.OperationID] = where
			for _, p := range pathParam.FindAllStringSubmatch(path, -1) {
				if !strings.Contains(string(raw)+string(item["parameters"]), `"`+p[1]+`"`) {
					t.Errorf("%s does not describe path parameter %q", where, p[1])
				}
			}
		}
	}
}

func TestOpenAPISpecIsServedWithoutCredentials(t *testing.T) {
	e := newEnv(t)
	w := client{e: e}.raw(http.MethodGet, "/api/v1/openapi.json", nil, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || w.Body.String() != string(Spec) {
		t.Fatalf("status %d, type %q", w.Code, w.Header().Get("Content-Type"))
	}
}
