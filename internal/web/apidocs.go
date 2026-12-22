package web

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"maps"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"teampages/internal/auth"
	"teampages/internal/i18n"

	"teampages/internal/api"
)

var apiDocsTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/api_docs.html"))
})

var apiDocsModel = mustAPIDocs(api.Spec)

type apiDocsView struct {
	viewData
	Docs apiDocs
}

type apiDocs struct {
	Description, Server string
	Tags                []apiTag
	Schemas             []apiSchema
}

type apiTag struct {
	Name string
	Ops  []apiOp
}

type apiOp struct {
	Method, Path, Summary, Description, Access, Curl string
	AccessScopes                                     []string
	Params                                           []apiField
	Body                                             *apiBody
	Responses                                        []apiResponse
}

type apiField struct {
	Name, In, Description string
	Type                  apiType
	Required              bool
}

type apiBody struct {
	ContentType string
	Type        apiType
	Fields      []apiField
}

type apiResponse struct {
	Code, Description string
	Type              apiType
}

type apiSchema struct {
	Name, Description string
	Type              apiType
	Fields            []apiField
}

// apiType is a schema shown as text; Ref names the component schema it links to.
type apiType struct{ Text, Ref string }

type specSchema struct {
	Ref         string                 `json:"$ref"`
	Type        any                    `json:"type"`
	Format      string                 `json:"format"`
	Enum        []any                  `json:"enum"`
	Items       *specSchema            `json:"items"`
	AllOf       []specSchema           `json:"allOf"`
	Properties  map[string]*specSchema `json:"properties"`
	Required    []string               `json:"required"`
	Description string                 `json:"description"`
}

type specMedia struct {
	Schema   specSchema        `json:"schema"`
	Example  any               `json:"example"`
	CurlForm map[string]string `json:"x-curl-form"`
}

type specParam struct {
	Name        string     `json:"name"`
	In          string     `json:"in"`
	Required    bool       `json:"required"`
	Description string     `json:"description"`
	Schema      specSchema `json:"schema"`
}

type specResponse struct {
	Ref         string               `json:"$ref"`
	Description string               `json:"description"`
	Content     map[string]specMedia `json:"content"`
}

type specOperation struct {
	Tags        []string    `json:"tags"`
	Summary     string      `json:"summary"`
	Description string      `json:"description"`
	Parameters  []specParam `json:"parameters"`
	Security    *[]any      `json:"security"`
	Scopes      []string    `json:"x-scopes"`
	RequestBody *struct {
		Content map[string]specMedia `json:"content"`
	} `json:"requestBody"`
	Responses map[string]specResponse `json:"responses"`
}

type specFile struct {
	Info struct {
		Description string `json:"description"`
	} `json:"info"`
	Servers []struct {
		URL string `json:"url"`
	} `json:"servers"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas   map[string]specSchema   `json:"schemas"`
		Responses map[string]specResponse `json:"responses"`
	} `json:"components"`
}

var docMethods = []string{"get", "post", "put", "patch", "delete"}

var scopeLabels = map[string]string{"full": "Toàn quyền", "read": "Chỉ đọc", "clips": "Chỉ tiện ích"}

func mustAPIDocs(raw []byte) apiDocs {
	d, err := buildAPIDocs(raw)
	if err != nil {
		panic(fmt.Sprintf("openapi.json: %v", err))
	}
	return d
}

func buildAPIDocs(raw []byte) (apiDocs, error) {
	var s specFile
	if err := json.Unmarshal(raw, &s); err != nil {
		return apiDocs{}, err
	}
	if len(s.Servers) == 0 {
		return apiDocs{}, fmt.Errorf("no server")
	}
	d := apiDocs{Description: s.Info.Description, Server: s.Servers[0].URL}
	byTag := map[string][]apiOp{}
	for _, p := range slices.Sorted(maps.Keys(s.Paths)) {
		item := s.Paths[p]
		var shared []specParam
		if pp, ok := item["parameters"]; ok {
			if err := json.Unmarshal(pp, &shared); err != nil {
				return apiDocs{}, err
			}
		}
		for _, m := range docMethods {
			rawOp, ok := item[m]
			if !ok {
				continue
			}
			var o specOperation
			if err := json.Unmarshal(rawOp, &o); err != nil {
				return apiDocs{}, err
			}
			op, err := docOp(s, d.Server, m, p, append(slices.Clone(shared), o.Parameters...), o)
			if err != nil {
				return apiDocs{}, err
			}
			byTag[o.Tags[0]] = append(byTag[o.Tags[0]], op)
		}
	}
	for _, t := range s.Tags {
		d.Tags = append(d.Tags, apiTag{t.Name, byTag[t.Name]})
	}
	for _, name := range slices.Sorted(maps.Keys(s.Components.Schemas)) {
		sc := s.Components.Schemas[name]
		d.Schemas = append(d.Schemas, apiSchema{Name: name, Description: sc.Description, Type: typeOf(sc), Fields: fieldsOf(sc)})
	}
	return d, nil
}

func docOp(s specFile, server, method, p string, params []specParam, o specOperation) (apiOp, error) {
	op := apiOp{Method: strings.ToUpper(method), Path: p, Summary: o.Summary, Description: o.Description}
	op.Access, op.AccessScopes = access(o)
	for _, prm := range params {
		op.Params = append(op.Params, apiField{Name: prm.Name, In: prm.In, Description: prm.Description, Type: typeOf(prm.Schema), Required: prm.Required})
	}
	var media *specMedia
	if o.RequestBody != nil {
		for _, ct := range slices.Sorted(maps.Keys(o.RequestBody.Content)) {
			m := o.RequestBody.Content[ct]
			media = &m
			op.Body = &apiBody{ContentType: ct, Type: typeOf(m.Schema)}
			if m.Schema.Ref == "" {
				op.Body.Fields = fieldsOf(m.Schema)
			}
		}
	}
	binary := ""
	for _, code := range slices.Sorted(maps.Keys(o.Responses)) {
		r := o.Responses[code]
		if r.Ref != "" {
			r = s.Components.Responses[path.Base(r.Ref)]
		}
		out := apiResponse{Code: code, Description: r.Description}
		for ct, m := range r.Content {
			out.Type = typeOf(m.Schema)
			if ct != "application/json" {
				binary = ct
			}
		}
		op.Responses = append(op.Responses, out)
	}
	curl, err := curlExample(server, op, o, media, binary != "")
	op.Curl = curl
	return op, err
}

func access(o specOperation) (string, []string) {
	if o.Security != nil && len(*o.Security) == 0 {
		return "Công khai, không cần xác thực", nil
	}
	if len(o.Scopes) == 0 {
		return "Chỉ phiên đăng nhập (khoá API bị từ chối)", nil
	}
	labels := make([]string, len(o.Scopes))
	for i, sc := range o.Scopes {
		labels[i] = cmp.Or(scopeLabels[sc], sc)
	}
	return "Phiên đăng nhập hoặc khoá API: {0}", labels
}

var pathParam = regexp.MustCompile(`\{([^}]+)\}`)

func curlExample(server string, op apiOp, o specOperation, media *specMedia, binary bool) (string, error) {
	url := server + pathParam.ReplaceAllStringFunc(op.Path, func(m string) string { return strings.ToUpper(m[1 : len(m)-1]) })
	var query []string
	for _, p := range op.Params {
		if p.In == "query" && p.Required {
			query = append(query, p.Name+"="+strings.ToUpper(p.Name))
		}
	}
	if len(query) > 0 {
		url += "?" + strings.Join(query, "&")
	}
	first := "curl " + url
	if op.Method != http.MethodGet {
		first = "curl -X " + op.Method + " " + url
	}
	lines := []string{first}
	if o.Security == nil || len(*o.Security) > 0 {
		lines = append(lines, `-H "Authorization: Bearer $ARTIFOLD_TOKEN"`)
	}
	if media != nil && media.CurlForm != nil {
		for _, k := range slices.Sorted(maps.Keys(media.CurlForm)) {
			lines = append(lines, fmt.Sprintf(`-F "%s=%s"`, k, media.CurlForm[k]))
		}
	} else if media != nil && media.Example != nil {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(media.Example); err != nil {
			return "", err
		}
		lines = append(lines, `-H "Content-Type: application/json"`,
			"-d '"+strings.ReplaceAll(strings.TrimSpace(b.String()), "'", `'\''`)+"'")
	}
	if binary {
		lines = append(lines, "-o "+path.Base(op.Path))
	}
	return strings.Join(lines, " \\\n  "), nil
}

func typeOf(s specSchema) apiType {
	switch {
	case s.Ref != "":
		name := path.Base(s.Ref)
		return apiType{name, name}
	case len(s.AllOf) > 0:
		parts := make([]string, len(s.AllOf))
		for i, p := range s.AllOf {
			parts[i] = typeOf(p).Text
		}
		return apiType{Text: strings.Join(parts, " + "), Ref: typeOf(s.AllOf[0]).Ref}
	case s.Items != nil:
		t := typeOf(*s.Items)
		return apiType{t.Text + "[]", t.Ref}
	case len(s.Enum) > 0:
		vals := make([]string, len(s.Enum))
		for i, v := range s.Enum {
			b, _ := json.Marshal(v)
			vals[i] = string(b)
		}
		return apiType{Text: strings.Join(vals, " | ")}
	case len(s.Properties) > 0:
		return apiType{Text: "{" + strings.Join(slices.Sorted(maps.Keys(s.Properties)), ", ") + "}"}
	}
	var types []string
	switch t := s.Type.(type) {
	case string:
		types = []string{t}
	case []any:
		for _, v := range t {
			types = append(types, fmt.Sprint(v))
		}
	}
	text := cmp.Or(strings.Join(types, " | "), "any")
	if s.Format != "" {
		text += " (" + s.Format + ")"
	}
	return apiType{Text: text}
}

func fieldsOf(s specSchema) []apiField {
	var out []apiField
	for _, part := range s.AllOf {
		if part.Ref == "" {
			out = append(out, fieldsOf(part)...)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		p := s.Properties[name]
		out = append(out, apiField{Name: name, Description: p.Description, Type: typeOf(*p), Required: slices.Contains(s.Required, name)})
	}
	return out
}

func (h pageHandlers) apiDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Accept-Language, Cookie")
	var saved string
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		if u, err := h.d.Auth.SessionUser(r.Context(), c.Value); err == nil {
			saved = u.Lang
		}
	}
	v := apiDocsView{viewData: viewData{Lang: i18n.ForRequest(r, saved), Title: "API", AssetVersion: assetVersion}, Docs: apiDocsModel}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := apiDocsTmpl.For(v.Lang).ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render api docs: %v", err)
	}
}
