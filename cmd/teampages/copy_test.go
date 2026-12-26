package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

const leak = "RIENG-TU"

type copyEnv struct {
	*lockEnv
	reader auth.User
}

func newCopyEnv(t *testing.T) copyEnv {
	t.Helper()
	e := copyEnv{lockEnv: newLockEnv(t)}
	e.reader = mustUser(t, e.a, "reader@example.com")
	return e
}

func (e copyEnv) exec(q string, args ...any) {
	e.Helper()
	_, err := e.db.Exec(q, args...)
	e.must(err)
}

func (e copyEnv) shared(id string) {
	e.Helper()
	e.must(e.a.pages.SetShare(context.Background(), e.owner, id, e.reader.Email, pages.RoleView))
}

func (e copyEnv) names(id, text string) string {
	return strings.NewReplacer("$SRC", id, "$ME", fmt.Sprint(e.reader.ID), "$OWNER", fmt.Sprint(e.owner.ID), "$LEAK", leak).Replace(text)
}

func (e copyEnv) records(id string) map[string]string {
	e.Helper()
	rows, err := e.db.Query(`SELECT coll || '/' || id, data FROM live_records WHERE page_id = ? AND deleted = 0`, id)
	e.must(err)
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		e.must(rows.Scan(&k, &v))
		out[k] = v
	}
	e.must(rows.Err())
	return out
}

func (e copyEnv) fill(id string, recs map[string]string) {
	e.Helper()
	e.exec(`DELETE FROM live_records WHERE page_id = ?`, id)
	for k, data := range recs {
		coll, rid, _ := strings.Cut(k, "/")
		e.exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES (?, ?, ?, ?, 1, ?, 1, 0)`, id, coll, rid, e.names(id, data), e.owner.ID)
	}
	e.exec(`UPDATE live_stores SET seq = 1, records = ? WHERE page_id = ?`, len(recs), id)
}

func pointers(e *lockEnv) map[string][]string {
	e.Helper()
	rows, err := e.db.Query(`SELECT m.name, c.name FROM sqlite_master m JOIN pragma_table_info(m.name) c
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' AND (c.name LIKE '%page%' AND c.name <> 'page_no' OR c.name IN ('form_id', 'sheet_id', 'host_id', 'dst_id', 'src_id', 'target_id')
			OR EXISTS (SELECT 1 FROM pragma_foreign_key_list(m.name) f WHERE f."from" = c.name AND f."table" = 'pages'))`)
	e.must(err)
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var table, col string
		e.must(rows.Scan(&table, &col))
		out[table] = append(out[table], col)
	}
	e.must(rows.Err())
	return out
}

func (e copyEnv) stored(id string) string {
	e.Helper()
	var all strings.Builder
	for table := range pointers(e.lockEnv) {
		rows, err := e.db.Query(`SELECT * FROM "` + table + `"`)
		e.must(err)
		cols, err := rows.Columns()
		e.must(err)
		for rows.Next() {
			vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			e.must(rows.Scan(ptrs...))
			if line := fmt.Sprintf("%s %s", table, vals); strings.Contains(line, id) {
				all.WriteString(line + "\n")
			}
		}
		e.must(rows.Close())
	}
	e.must(filepath.WalkDir(filepath.Dir(filepath.Dir(e.a.pages.FileOnDisk(id, 1, "index.html"))), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		all.WriteString(p + " " + string(b) + "\n")
		return err
	}))
	return all.String()
}

func (e copyEnv) copyOf(u auth.User, id string, mine bool) pages.Page {
	e.Helper()
	p, err := e.a.pages.Copy(context.Background(), u, id, pages.CopyInput{Title: "Bản sao", KeepMine: mine})
	e.must(err)
	return p
}

type copyCase struct {
	name, kind string
	mine       bool
	src, want  map[string]string
}

const drawn = `"type":"note","x":0,"y":0,"w":100,"h":100`

var copyCases = []copyCase{
	{"board", "board", false, map[string]string{
		"meta/board":  `{"la":"$LEAK","v":1,"order":["n1","n2","n3"],"present":["n2","n1"]}`,
		"elements/n1": `{` + drawn + `,"text":"mở"}`,
		"elements/n2": `{` + drawn + `,"text":"$LEAK","hidden":$OWNER}`,
		"elements/n3": `{` + drawn + `,"text":"của tôi","hidden":$ME}`,
		"elements/a1": `{"type":"arrow","from":"n1","to":"n2","text":"$LEAK"}`,
		"elements/a2": `{"type":"arrow","from":"n1","to":"n3"}`,
		"elements/e1": `{"type":"embed","x":0,"y":0,"w":300,"h":300,"page":"$SRC"}`,
		"elements/l1": `{` + drawn + `,"text":"x","link":"https://pages.example.com/a/$SRC#phan"}`,
		"elements/l2": `{` + drawn + `,"text":"x","link":"https://pages.example.com/a/$SRC/attachments/1"}`,
		"comments/c1": `{"x":1,"y":1,"text":"$LEAK","by":"$LEAK","uid":$OWNER,"at":1}`,
		"retro/board": `{"round":"r1","votes":3,"open":1,"hide":1}`,
		"votes/u1":    `{"round":"r1","items":{"n1":1},"uid":$OWNER}`,
	}, map[string]string{
		"meta/board":  `{"v":1,"order":["n1","n3"],"present":["n1"]}`,
		"elements/n1": `{` + drawn + `,"text":"mở"}`,
		"elements/n3": `{` + drawn + `,"text":"của tôi"}`,
		"elements/a2": `{"type":"arrow","from":"n1","to":"n3"}`,
		"elements/e1": `{"type":"embed","x":0,"y":0,"w":300,"h":300,"page":"$NEW"}`,
		"elements/l1": `{` + drawn + `,"text":"x","link":"https://pages.example.com/a/$NEW#phan"}`,
		"elements/l2": `{` + drawn + `,"text":"x","link":"https://pages.example.com/a/$SRC/attachments/1"}`,
	}},
	{"doc", doc.Kind.Name, false, docCopied, map[string]string{
		"blocks/b1": `{"at":"a1","type":"paragraph","runs":[{"t":"giữ bỏ"}]}`,
		"blocks/b2": `{"at":"a2","type":"check","runs":[{"t":"việc"}],"due":"2030-01-02","checked":1}`,
		"blocks/b3": `{"at":"a3","type":"check","runs":[{"t":"của tôi"}],"due":"2030-01-02"}`,
		"blocks/b4": `{"at":"a4","type":"quote","poll":{"q":"Ăn gì?","choices":[{"id":"a","t":"Phở"},{"id":"b","t":"Bún"}]},"runs":[{"t":"Ăn gì?\n- Phở\n- Bún"}]}`,
		"blocks/b5": `{"at":"a5","type":"embed","page":"$NEW","block":"b1"}`,
		"blocks/b6": `{"at":"a6","type":"embed","page":"` + otherPage + `"}`,
		"blocks/b7": `{"at":"a7","type":"paragraph","runs":[{"t":"xem","a":"https://pages.example.com/a/$NEW#block=b1"},{"t":"kia","a":"https://pages.example.com/a/` + otherPage + `"}]}`,
	}},
	{"doc, my tasks kept", doc.Kind.Name, true, docCopied, map[string]string{
		"blocks/b1": `{"at":"a1","type":"paragraph","runs":[{"t":"giữ bỏ"}]}`,
		"blocks/b2": `{"at":"a2","type":"check","runs":[{"t":"việc"}],"due":"2030-01-02","checked":1}`,
		"blocks/b3": `{"at":"a3","type":"check","runs":[{"t":"của tôi"}],"due":"2030-01-02","who":$ME}`,
		"blocks/b4": `{"at":"a4","type":"quote","poll":{"q":"Ăn gì?","choices":[{"id":"a","t":"Phở"},{"id":"b","t":"Bún"}]},"runs":[{"t":"Ăn gì?\n- Phở\n- Bún"}]}`,
		"blocks/b5": `{"at":"a5","type":"embed","page":"$NEW","block":"b1"}`,
		"blocks/b6": `{"at":"a6","type":"embed","page":"` + otherPage + `"}`,
		"blocks/b7": `{"at":"a7","type":"paragraph","runs":[{"t":"xem","a":"https://pages.example.com/a/$NEW#block=b1"},{"t":"kia","a":"https://pages.example.com/a/` + otherPage + `"}]}`,
	}},
	{"tasks", tasks.Kind.Name, false, tasksCopied, tasksWant("")},
	{"tasks, my tasks kept", tasks.Kind.Name, true, tasksCopied, tasksWant(`,"assignees":[$ME]`)},
	{"form", form.Kind.Name, false, map[string]string{
		"settings/form": `{"la":"$LEAK","title":"Khảo sát","description":"Mô tả","confirm":"Cảm ơn","public":1,"closed":1,"files":1}`,
		"fields/q1":     `{"la":"$LEAK","at":"a1","type":"text","label":"Tên","required":1}`,
		"sys/form":      `{"sheet":"$LEAK","count":4}`,
	}, map[string]string{
		"settings/form": `{"title":"Khảo sát","description":"Mô tả","confirm":"Cảm ơn"}`,
		"fields/q1":     `{"at":"a1","type":"text","label":"Tên","required":1}`,
	}},
	{"dashboard", dashboard.Kind.Name, false, map[string]string{
		"settings/main": `{"public":1}`,
		"cards/k1":      `{"la":"$LEAK","la":"$LEAK","type":"kpi","x":0,"y":0,"w":4,"h":2,"title":"Số","source":{"page":"` + otherPage + `","kind":"sheet","range":"A1","agg":"sum"},"by":$OWNER}`,
	}, map[string]string{
		"cards/k1": `{"type":"kpi","x":0,"y":0,"w":4,"h":2,"title":"Số","source":{"page":"` + otherPage + `","kind":"sheet","range":"A1","agg":"sum"},"by":$ME}`,
	}},
	{"db", livedb.Kind.Name, false, dbCopied, dbWant("", `[{"prop":"p1","op":"eq","val":"x"},{"prop":"title","op":"contains","val":"D"}]`)},
	{"db, my rows kept", livedb.Kind.Name, true, dbCopied, dbWant(`,"p2":[$ME]`, `[{"prop":"p1","op":"eq","val":"x"},{"prop":"p2","op":"eq","val":$ME},{"prop":"title","op":"contains","val":"D"}]`)},
	{"sheet", sheet.Kind.Name, false, map[string]string{
		"meta/sheet":     `{"la":"$LEAK","v":1,"title":"Bảng","tabs":["t1","t2"],"tz":"Asia/Ho_Chi_Minh"}`,
		"tabs/t1":        `{"la":"$LEAK","name":"Chính"}`,
		"tabs/t2":        `{"name":"$LEAK","gone":1}`,
		"cols/c1":        `{"la":"$LEAK","tab":"t1","at":"a1","w":90}`,
		"cols/c2":        `{"tab":"t1","at":"a2","gone":1}`,
		"cols/c3":        `{"tab":"t2","at":"a1"}`,
		"rows/r1":        `{"tab":"t1","at":"a1","c1":{"in":5},"c2":{"in":"$LEAK"},"cx":{"in":"$LEAK"}}`,
		"rows/r2":        `{"tab":"t1","at":"a2","c1":{"in":"$LEAK"},"gone":1}`,
		"rows/r4":        `{"tab":"t1","at":"a3","c1":{"in":"=SUM({r:r1,c:c1}:{r:r2,c:c1})+{t:t2,r:r3,c:c3}"}}`,
		"rows/r3":        `{"tab":"t2","at":"a1","c3":{"in":"$LEAK"}}`,
		"protections/p1": `{"tab":"t1","range":"{r:r1,c:c1}","members":[$OWNER]}`,
		"names/n1":       `{"tab":"t1","range":"{r:r1,c:c1}","name":"$LEAK","gone":1}`,
	}, map[string]string{
		"meta/sheet": `{"v":1,"title":"Bảng","tabs":["t1"],"tz":"Asia/Ho_Chi_Minh"}`,
		"tabs/t1":    `{"name":"Chính"}`,
		"cols/c1":    `{"tab":"t1","at":"a1","w":90}`,
		"rows/r1":    `{"tab":"t1","at":"a1","c1":{"in":5}}`,
		"rows/r2":    `{"tab":"t1","at":"a2","gone":1}`,
		"rows/r4":    `{"tab":"t1","at":"a3","c1":{"in":"=SUM({r:r1,c:c1}:{r:r2,c:c1})+{t:t2,r:r3,c:c3}"}}`,
	}},
	{"design", design.Kind.Name, false, map[string]string{
		"meta/design":   `{"la":"$LEAK","v":1,"title":"Mẫu","order":["f1","f2"]}`,
		"artboards/f1":  `{"la":"$LEAK","name":"Khung","kind":"web","x":0,"y":0,"w":300,"h":300,"start":1}`,
		"artboards/f2":  `{"name":"$LEAK","kind":"web","x":0,"y":0,"w":300,"h":300,"gone":1}`,
		"html/f1":       `{"la":"$LEAK","html":"<p>a</p>"}`,
		"html/f2":       `{"html":"$LEAK"}`,
		"components/m1": `{"la":"$LEAK","name":"Nút","html":"<b>x</b>","css":""}`,
		"comments/c1":   `{"board":"f1","x":0.5,"y":0.5,"text":"$LEAK","by":"$LEAK","uid":$OWNER,"at":1}`,
	}, map[string]string{
		"meta/design":   `{"v":1,"title":"Mẫu","order":["f1"]}`,
		"artboards/f1":  `{"name":"Khung","kind":"web","x":0,"y":0,"w":300,"h":300,"start":1}`,
		"html/f1":       `{"html":"<p>a</p>"}`,
		"components/m1": `{"name":"Nút","html":"<b>x</b>","css":""}`,
	}},
}

const otherPage = "11111111-2222-4333-8444-555555555555"

var docCopied = map[string]string{
	"blocks/b1":   `{"la":"$LEAK","at":"a1","type":"paragraph","runs":[{"t":"giữ "},{"t":"$LEAK","s":"s1","k":"+","u":$OWNER,"n":"$LEAK","w":1},{"t":"bỏ","s":"s1","k":"-","u":$OWNER,"n":"$LEAK","w":1}]}`,
	"blocks/b2":   `{"at":"a2","type":"check","runs":[{"t":"việc"}],"due":"2030-01-02","checked":1,"who":$OWNER}`,
	"blocks/b3":   `{"at":"a3","type":"check","runs":[{"t":"của tôi"}],"due":"2030-01-02","who":$ME}`,
	"blocks/b4":   `{"at":"a4","type":"quote","poll":{"q":"Ăn gì?","choices":[{"id":"a","t":"Phở"},{"id":"b","t":"Bún"}],"close":5},"runs":[{"t":"Ăn gì?\n- Phở\n- Bún"}]}`,
	"blocks/b5":   `{"at":"a5","type":"embed","page":"$SRC","block":"b1"}`,
	"blocks/b6":   `{"at":"a6","type":"embed","page":"` + otherPage + `"}`,
	"blocks/b7":   `{"at":"a7","type":"paragraph","runs":[{"t":"xem","a":"https://pages.example.com/a/$SRC#block=b1"},{"t":"kia","a":"https://pages.example.com/a/` + otherPage + `"}]}`,
	"comments/c1": `{"block":"b1","text":"$LEAK","by":"$LEAK","uid":$OWNER,"at":1}`,
}

var tasksCopied = map[string]string{
	"columns/c1":  `{"la":"$LEAK","at":"a1","title":"Cần làm"}`,
	"columns/c2":  `{"at":"a2","title":"Hoàn tất","done":1}`,
	"labels/l1":   `{"la":"$LEAK","name":"Gấp","color":"pink"}`,
	"cards/k1":    `{"column":"c1","at":"a1","title":"A","desc":[{"t":"mô tả "},{"t":"$LEAK","s":"s1","k":"+","u":$OWNER,"n":"$LEAK","w":1},{"t":"cũ","s":"s1","k":"-","u":$OWNER,"n":"$LEAK","w":1}],"assignees":[$OWNER,$ME],"due":"2030-01-02","start":"2030-01-01","labels":["l1"],"checklist":[{"t":"một","done":1},{"t":"hai"}],"links":[{"id":"$SRC","title":"Trang này"},{"id":"` + otherPage + `","title":"Khác"}],"recur":{"every":"weekly","interval":1},"estimate":2.5}`,
	"cards/k2":    `{"column":"c2","at":"a1","title":"B","assignees":[$OWNER],"recur":{"every":"weekly","interval":1},"due":"2030-01-02","deps":["k1"]}`,
	"comments/c1": `{"card":"k1","text":"$LEAK","by":"$LEAK","uid":$OWNER,"at":1}`,
}

func tasksWant(mine string) map[string]string {
	return map[string]string{
		"columns/c1": `{"at":"a1","title":"Cần làm"}`, "columns/c2": tasksCopied["columns/c2"], "labels/l1": `{"name":"Gấp","color":"pink"}`,
		"cards/k1": `{"column":"c1","at":"a1","title":"A","desc":[{"t":"mô tả cũ"}]` + mine + `,"due":"2030-01-02","start":"2030-01-01","labels":["l1"],"checklist":[{"t":"một","done":1},{"t":"hai"}],"links":[{"id":"$NEW","title":"Trang này"},{"id":"` + otherPage + `","title":"Khác"}],"recur":{"every":"weekly","interval":1},"estimate":2.5}`,
		"cards/k2": `{"column":"c2","at":"a1","title":"B","due":"2030-01-02","deps":["k1"]}`,
	}
}

var dbCopied = map[string]string{
	"props/p1":    `{"la":"$LEAK","at":"a1","name":"Chữ","type":"text"}`,
	"props/p2":    `{"at":"a2","name":"Người","type":"person"}`,
	"props/p3":    `{"at":"a3","name":"Con","type":"relation","target":"$SRC"}`,
	"props/p4":    `{"at":"a4","name":"Khách","type":"relation","target":"` + otherPage + `"}`,
	"rows/w1":     `{"at":"a1","title":"Dòng","p1":"x","p2":[$OWNER,$ME],"p3":["w1"],"p4":["z9"],"cu":"$LEAK"}`,
	"views/v1":    `{"la":"$LEAK","at":"a1","name":"Bảng","type":"table","filters":[{"prop":"p1","op":"eq","val":"x"},{"prop":"p2","op":"eq","val":$OWNER},{"prop":"p2","op":"eq","val":$ME},{"prop":"cu","op":"eq","val":$OWNER},{"prop":"cu","op":"contains","val":"$LEAK"},{"prop":"title","op":"contains","val":"D"}]}`,
	"body/b1":     `{"la":"$LEAK","row":"w1","at":"a1","type":"paragraph","runs":[{"t":"nội dung"}]}`,
	"body/b2":     `{"row":"w0","at":"a1","type":"paragraph","runs":[{"t":"$LEAK"}]}`,
	"comments/c1": `{"row":"w1","text":"$LEAK","by":"$LEAK","uid":$OWNER,"at":1}`,
}

func dbWant(mine, filters string) map[string]string {
	return map[string]string{
		"props/p1": `{"at":"a1","name":"Chữ","type":"text"}`, "props/p2": dbCopied["props/p2"], "props/p4": dbCopied["props/p4"], "body/b1": `{"row":"w1","at":"a1","type":"paragraph","runs":[{"t":"nội dung"}]}`,
		"props/p3": `{"at":"a3","name":"Con","type":"relation","target":"$NEW"}`,
		"rows/w1":  `{"at":"a1","title":"Dòng","p1":"x"` + mine + `,"p3":["w1"],"p4":["z9"]}`,
		"views/v1": `{"at":"a1","name":"Bảng","type":"table","filters":` + filters + `}`,
	}
}

func jsonEqual(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatalf("%v: %s", err, a)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return reflect.DeepEqual(x, y)
}

func TestACopyHoldsWhatItsMakerSeesAndNothingElse(t *testing.T) {
	e := newCopyEnv(t)
	for _, c := range copyCases {
		t.Run(c.name, func(t *testing.T) {
			e := copyEnv{&lockEnv{}, e.reader}
			*e.lockEnv = *newLockEnv(t)
			e.reader = mustUser(t, e.a, "reader@example.com")
			src := e.page(c.kind, "")
			e.fill(src, c.src)
			e.shared(src)
			before := e.records(src)
			p := e.copyOf(e.reader, src, c.mine)

			got, want := e.records(p.ID), map[string]string{}
			for k, v := range c.want {
				want[k] = strings.ReplaceAll(e.names(src, v), "$NEW", p.ID)
			}
			if c.kind == form.Kind.Name {
				delete(got, "sys/form")
			}
			for _, k := range slices.Sorted(maps.Keys(got)) {
				if w, ok := want[k]; !ok {
					t.Errorf("%s went along: %s", k, got[k])
				} else if !jsonEqual(t, got[k], w) {
					t.Errorf("%s = %s\nwant %s", k, got[k], w)
				}
				delete(want, k)
			}
			for k := range want {
				t.Errorf("%s stayed behind", k)
			}
			if all := e.stored(p.ID); strings.Contains(all, leak) {
				t.Errorf("the copy holds what its maker may not see:\n%s", all)
			}
			if !reflect.DeepEqual(e.records(src), before) {
				t.Error("copying changed the source")
			}
		})
	}
}

func TestEveryCollectionIsCopiedOrLeftOnPurpose(t *testing.T) {
	covered := map[string]bool{}
	for _, c := range copyCases {
		covered[c.kind] = true
	}
	for _, k := range pageKinds {
		if !covered[k.Name] {
			t.Errorf("no test copies a %s", k.Name)
		}
		if k.Copy == nil {
			t.Errorf("%s does not say what a copy takes", k.Name)
			continue
		}
		if len(k.Colls) == 0 {
			t.Errorf("%s names no collections", k.Name)
		}
		for _, coll := range k.Colls {
			_, takes := k.Copy.Takes[coll]
			if leaves := slices.Contains(k.Copy.Leaves, coll); takes == leaves {
				t.Errorf("%s/%s: takes %v, leaves %v; say exactly one", k.Name, coll, takes, leaves)
			}
			if takes && slices.Contains(k.Private, coll) {
				t.Errorf("%s/%s is private and copied", k.Name, coll)
			}
		}
		if n := len(k.Copy.Takes) + len(k.Copy.Leaves); n != len(k.Colls) {
			t.Errorf("%s decides on %d collections and has %d", k.Name, n, len(k.Colls))
		}
	}
}
