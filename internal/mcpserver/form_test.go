package mcpserver

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/live/form"
	"teampages/internal/pages"
)

const formShell = `<link rel="stylesheet" href="_rt/form@1.css"><script src="_rt/live@1.js" defer></script><script src="_rt/sheet-engine@1.js" defer></script>` +
	`<script src="_rt/form-edit@1.js" defer></script><script src="_rt/form@1.js" defer></script><div id="form"></div>`

func TestFormReadWrite(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, edKey := e.user(t, "editor@example.com")
	_, vKey := e.user(t, "viewer@example.com")
	var pub PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "Khảo sát", Files: append(site(formShell),
		FileIn{Path: "form.json", Content: `{"title":"Khảo sát","fields":[{"type":"text","label":"Tên","required":true}]}`})}, &pub)
	for email, role := range map[string]pages.Role{"editor@example.com": pages.RoleEdit, "viewer@example.com": pages.RoleView} {
		if err := e.pages.SetShare(context.Background(), owner, pub.ID, email, role); err != nil {
			t.Fatal(err)
		}
	}
	es, vs := e.session(t, edKey), e.session(t, vKey)

	var rd FormReadOut
	mustCall(t, vs, "form_read", FormReadIn{ID: pub.ID}, &rd)
	if rd.Settings.Title != "Khảo sát" || len(rd.Fields) != 1 || rd.Fields[0].Label != "Tên" || !rd.Fields[0].Required || rd.Settings.Closed {
		t.Fatalf("first read = %+v", rd)
	}
	name := rd.Fields[0].ID

	yes, desc := true, "Mô tả mới"
	mustCall(t, e.session(t, oKey), "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{{Settings: &FormSettingsIn{Public: &yes}}}}, nil)
	var out FormWriteOut
	mustCall(t, es, "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{
		{Settings: &FormSettingsIn{Description: &desc}},
		{AddField: &FormFieldIn{Type: "choice", Label: "Phòng", Options: []string{"A", "B"}, Required: true}},
		{AddField: &FormFieldIn{Type: "heading", Label: "Phần 1", First: true}},
		{UpdateField: &FormFieldUpdate{ID: name, Label: ptr("Họ tên"), Help: ptr("Ghi đủ")}},
	}}, &out)
	if len(out.IDs) != 2 {
		t.Fatalf("ids = %v", out.IDs)
	}
	mustCall(t, es, "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{{MoveField: &FormMove{ID: out.IDs[0], First: true}}, {MoveField: &FormMove{ID: out.IDs[0], After: name}}}}, nil)
	mustCall(t, vs, "form_read", FormReadIn{ID: pub.ID}, &rd)
	var got []string
	for _, f := range rd.Fields {
		got = append(got, f.Type+":"+f.Label)
	}
	if strings.Join(got, ",") != "heading:Phần 1,text:Họ tên,choice:Phòng" || rd.Fields[1].Help != "Ghi đủ" || !rd.Settings.Public || rd.Settings.Description != desc {
		t.Fatalf("after writes = %v %+v", got, rd.Settings)
	}

	mustCall(t, es, "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{{DeleteField: out.IDs[1]}}}, nil)
	mustCall(t, vs, "form_read", FormReadIn{ID: pub.ID}, &rd)
	if len(rd.Fields) != 2 {
		t.Fatalf("after delete = %+v", rd.Fields)
	}
	if err := call(t, es, "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{{AddField: &FormFieldIn{Type: "choice", Label: "Trống"}}}}, nil); err == "" {
		t.Error("choice without options accepted")
	}
	closed, title := true, "Tên mới"
	if msg := call(t, es, "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{{Settings: &FormSettingsIn{Closed: &closed}}}}, nil); !strings.Contains(msg, "chủ biểu mẫu") {
		t.Errorf("editor closing the form = %q", msg)
	}
	mustCall(t, es, "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{{Settings: &FormSettingsIn{Title: &title}}}}, nil)
	mustCall(t, e.session(t, oKey), "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{{Settings: &FormSettingsIn{Closed: &closed}}}}, nil)
	mustCall(t, vs, "form_read", FormReadIn{ID: pub.ID}, &rd)
	if !rd.Settings.Closed || rd.Settings.Title != title {
		t.Errorf("settings = %+v", rd.Settings)
	}
	if err := call(t, vs, "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{{DeleteField: name}}}, nil); err == "" {
		t.Error("viewer wrote the form")
	}
}

func TestFormWritePagesConditionsAndFiles(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	s := e.session(t, key)
	var pub PublishOut
	mustCall(t, s, "publish", PublishIn{Title: "Khảo sát", Files: append(site(formShell),
		FileIn{Path: "form.json", Content: `{"title":"Khảo sát","fields":[{"type":"choice","label":"Có hồ sơ?","options":["Có","Không"]},{"type":"text","label":"Tên"}]}`})}, &pub)
	read := func() (out FormReadOut) {
		t.Helper()
		mustCall(t, s, "form_read", FormReadIn{ID: pub.ID}, &out)
		return out
	}
	write := func(ops ...FormOp) { t.Helper(); mustCall(t, s, "form_write", FormWriteIn{ID: pub.ID, Ops: ops}, nil) }
	ask, name := read().Fields[0].ID, read().Fields[1].ID
	yes, no := true, false
	has := &form.Show{If: []form.Cond{{Q: ask, Op: form.OpIs, V: "Có"}}}
	write(FormOp{Settings: &FormSettingsIn{Files: &yes}},
		FormOp{AddField: &FormFieldIn{Type: "heading", Label: "Hồ sơ", Page: true}},
		FormOp{AddField: &FormFieldIn{Type: "file", Label: "Tệp", Kinds: []string{"pdf"}, Show: has}})
	got := read()
	if f := got.Fields[3]; !got.Settings.Files || !got.Fields[2].Page || f.Show == nil || f.Show.If[0].Q != ask || len(f.Kinds) != 1 {
		t.Fatalf("read back %+v", got)
	}
	cv := got.Fields[3].ID
	for want, op := range map[string]FormOp{
		"điều kiện": {UpdateField: &FormFieldUpdate{ID: cv, Show: &form.Show{If: []form.Cond{{Q: ask, Op: form.OpIs, V: "Có lẽ"}}}}},
		"phía trên": {UpdateField: &FormFieldUpdate{ID: ask, Show: &form.Show{If: []form.Cond{{Q: name, Op: form.OpSet}}}}},
	} {
		if msg := call(t, s, "form_write", FormWriteIn{ID: pub.ID, Ops: []FormOp{op}}, nil); !strings.Contains(msg, want) {
			t.Errorf("a condition that cannot work gave %q", msg)
		}
	}
	write(FormOp{UpdateField: &FormFieldUpdate{ID: cv, Kinds: pages.FormFileKinds, Show: &form.Show{}}}, FormOp{UpdateField: &FormFieldUpdate{ID: got.Fields[2].ID, Page: &no}})
	if got = read(); got.Fields[3].Show != nil || len(got.Fields[3].Kinds) != 5 || got.Fields[2].Page {
		t.Errorf("after clearing %+v", got.Fields)
	}
	write(FormOp{UpdateField: &FormFieldUpdate{ID: cv, Kinds: []string{"zip"}}}, FormOp{UpdateField: &FormFieldUpdate{ID: cv, Type: ptr("text")}})
	if got = read(); got.Fields[3].Kinds != nil {
		t.Errorf("kinds stay on a text question: %+v", got.Fields[3])
	}
}
