package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const (
	plainPages    = 400
	chainDepth    = 4
	chainPages    = 100
	sharedPages   = 100
	sharesPerPage = 5
	boardElements = 400
	sheetRows     = 500
	docBlocks     = 200
	taskCards     = 200
)

type dataset struct {
	Board, Sheet, Doc, Dashboard, Tasks string
	Plain                               []string
}

var (
	words      = strings.Fields("kế hoạch dự án báo cáo tuần khách hàng doanh thu thiết kế bản phát hành cuộc họp ngân sách nhân sự quy trình đào tạo kiểm thử hợp đồng vận hành sản phẩm mục tiêu tiến độ rủi ro")
	i18nScript = regexp.MustCompile(`<script src="_rt/i18n[^>]*></script>`)
)

func phrase(seed, n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = words[(seed*7+i*(seed%5+1))%len(words)]
	}
	return strings.Join(out, " ")
}

func prepare(ctx context.Context, s *site, accounts []account) (dataset, error) {
	var d dataset
	if len(accounts) < 2 {
		return d, errors.New("prepare needs at least two accounts")
	}
	b := builder{s, accounts}
	for i := range plainPages {
		id, err := b.plain(ctx, i, d.Plain)
		if err != nil {
			return d, err
		}
		d.Plain = append(d.Plain, id)
	}
	seeds := []struct {
		id                    *string
		template, title, seed string
		content               any
	}{
		{&d.Board, "retro", "Bảng trắng chung", "board.json", boardSeed()},
		{&d.Sheet, "ngan-sach", "Bảng tính chung", "sheet.json", sheetSeed()},
		{&d.Doc, "tai-lieu-trong", "Tài liệu chung", "doc.json", docSeed()},
		{&d.Dashboard, "bang-dieu-khien", "Bảng điều khiển chung", "dashboard.json", dashboardSeed()},
		{&d.Tasks, "bang-viec", "Bảng việc chung", "tasks.json", tasksSeed()},
	}
	for _, x := range seeds {
		var err error
		if *x.id, err = b.live(ctx, x.template, x.title, x.seed, x.content); err != nil {
			return d, fmt.Errorf("%s: %w", x.title, err)
		}
	}
	return d, errors.Join(b.protect(ctx, d.Sheet), b.bindCards(ctx, d), b.recurring(ctx, d.Tasks))
}

type builder struct {
	s        *site
	accounts []account
}

func (b builder) plain(ctx context.Context, i int, made []string) (string, error) {
	inChain := i < chainPages
	owner := b.accounts[i%len(b.accounts)]
	if inChain {
		owner = b.accounts[i/chainDepth%len(b.accounts)]
	}
	body := fmt.Sprintf("<!doctype html><meta charset=\"utf-8\"><title>%d</title><h1>%s</h1>", i, phrase(i, 5))
	for p := range 12 {
		body += "<p>" + phrase(i*13+p, 40) + "</p>"
	}
	id, err := b.s.upload(ctx, owner, map[string]string{"title": fmt.Sprintf("%s %d", phrase(i, 4), i)}, map[string][]byte{"index.html": []byte(body)})
	if err != nil {
		return "", err
	}
	path := "/pages/" + id
	if err := b.s.api(ctx, owner, http.MethodPut, path+"/tags", map[string]any{"tags": []string{words[i%len(words)], words[(i*3+1)%len(words)]}}, nil); err != nil {
		return "", err
	}
	switch {
	case inChain && i%chainDepth > 0:
		if err := b.confirmed(ctx, owner, path+"/parent", map[string]any{"parent_id": made[i-1]}); err != nil {
			return "", err
		}
		return id, b.confirmed(ctx, owner, path+"/inherit", map[string]any{"inherit": true})
	case i >= chainPages+sharedPages:
		return id, b.s.api(ctx, owner, http.MethodPut, path+"/team-access", map[string]string{"role": "viewer"}, nil)
	}
	for n := 1; n <= sharesPerPage; n++ {
		share := map[string]string{"email": b.accounts[(i+n*7)%len(b.accounts)].Email, "role": "editor"}
		if share["email"] == owner.Email {
			continue
		}
		if err := b.s.api(ctx, owner, http.MethodPut, path+"/shares", share, nil); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (b builder) confirmed(ctx context.Context, a account, path string, in map[string]any) error {
	err := b.s.api(ctx, a, http.MethodPut, path, in, nil)
	var refused *statusError
	if !errors.As(err, &refused) || refused.code != http.StatusConflict {
		return err
	}
	var ask struct{ Confirm string }
	if err := json.Unmarshal([]byte(refused.body), &ask); err != nil {
		return err
	}
	in["confirm"] = ask.Confirm
	return b.s.api(ctx, a, http.MethodPut, path, in, nil)
}

func (b builder) live(ctx context.Context, template, title, seedFile string, content any) (string, error) {
	owner := b.accounts[0]
	draft, err := b.s.upload(ctx, owner, map[string]string{"template": template, "title": title}, nil)
	if err != nil {
		return "", err
	}
	var frame struct{ URL string }
	if err := b.s.api(ctx, owner, http.MethodGet, "/pages/"+draft+"/frame-url", nil, &frame); err != nil {
		return "", err
	}
	shell, err := b.s.do(ctx, http.MethodGet, frame.URL, nil, nil)
	if err != nil {
		return "", err
	}
	seed, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	id, err := b.s.upload(ctx, owner, map[string]string{"title": title}, map[string][]byte{"index.html": i18nScript.ReplaceAll(shell, nil), seedFile: seed})
	if err != nil {
		return "", err
	}
	return id, errors.Join(
		b.s.api(ctx, owner, http.MethodPut, "/pages/"+id+"/team-access", map[string]string{"role": "editor"}, nil),
		b.s.api(ctx, owner, http.MethodDelete, "/pages/"+draft, nil, nil))
}

func (b builder) edit(ctx context.Context, page string, ops func(snapshot []record) ([]op, error)) error {
	m := &member{site: b.s, rec: newRecorder(), account: b.accounts[0]}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c, err := m.open(ctx, page)
	if err != nil {
		return err
	}
	defer c.close()
	list, err := ops(c.snapshot)
	if err != nil {
		return err
	}
	return c.send(ctx, list...)
}

func (b builder) protect(ctx context.Context, sheet string) error {
	return b.edit(ctx, sheet, func(snapshot []record) ([]op, error) {
		rows, cols, tabs := byPlace(snapshot, "rows"), byPlace(snapshot, "cols"), idsOf(snapshot, "tabs")
		if len(rows) < sheetRows || len(cols) < 10 || len(tabs) != 1 {
			return nil, errors.New("the sheet is not the one just made")
		}
		area := fmt.Sprintf("{r:%s,c:%s}:{r:%s,c:%s}", rows[sheetRows-20], cols[0], rows[sheetRows-1], cols[9])
		return []op{{Op: "set", Coll: "protections", ID: "p1", Data: map[string]any{"tab": tabs[0], "range": area, "members": []int64{}}}}, nil
	})
}

func (b builder) bindCards(ctx context.Context, d dataset) error {
	return b.edit(ctx, d.Dashboard, func([]record) ([]op, error) {
		source := func(extra map[string]any) map[string]any {
			extra["page"], extra["kind"] = d.Sheet, "sheet"
			return extra
		}
		sources := []map[string]any{
			source(map[string]any{"range": "A1:J101", "agg": "sum", "col": "D"}),
			source(map[string]any{"range": "A1:J501", "agg": "avg", "col": "E"}),
			source(map[string]any{"range": "A1:J501", "agg": "count", "col": "B"}),
			source(map[string]any{"range": "A1:D51", "chart": "bar", "label": "A", "series": []string{"B", "D"}}),
			source(map[string]any{"range": "A1:J101"}),
		}
		ops := make([]op, len(sources))
		for i, src := range sources {
			ops[i] = op{Op: "patch", Coll: "cards", ID: fmt.Sprint("c", i+1), Fields: map[string]any{"source": src}}
		}
		return ops, nil
	})
}

func (b builder) recurring(ctx context.Context, tasks string) error {
	return b.edit(ctx, tasks, func([]record) ([]op, error) {
		var ops []op
		for i := 1; i <= taskCards/2; i += 3 {
			ops = append(ops, op{Op: "patch", Coll: "cards", ID: fmt.Sprint("card", i), Fields: map[string]any{
				"due": "2030-01-07", "recur": map[string]any{"every": "weekly", "interval": 1}}})
		}
		return ops, nil
	})
}

func boardSeed() any {
	elements, order := map[string]any{}, []string{}
	for i := range boardElements {
		id := fmt.Sprint("n", i)
		order = append(order, id)
		elements[id] = map[string]any{"type": "shape", "kind": "rounded", "x": i % 25 * 220, "y": i / 25 * 200, "w": 190, "h": 160, "color": "yellow", "text": phrase(i, 8)}
	}
	return map[string]any{"meta": map[string]any{"v": 1, "title": "Bảng trắng chung", "order": order}, "elements": elements}
}

func sheetSeed() any {
	rows := [][]any{{"Hạng mục", "Số lượng", "Đơn giá", "Thành tiền", "Luỹ kế", "Ghi chú", "Thuế", "Sau thuế", "Tỷ lệ", "Trạng thái"}}
	for i := 2; i <= sheetRows; i++ {
		rows = append(rows, []any{phrase(i, 3), i % 17, 1000 + i%90, fmt.Sprintf("=B%d*C%d", i, i), fmt.Sprintf("=SUM(D$2:D%d)", i), "",
			fmt.Sprintf("=D%d*0.1", i), fmt.Sprintf("=D%d+G%d", i, i), fmt.Sprintf("=IF(E%d=0,0,D%d/E%d)", i, i, i), fmt.Sprintf("=IF(D%d>5000,\"Cao\",\"Thấp\")", i)})
	}
	return map[string]any{"tabs": map[string]any{"Ngân sách": rows}}
}

func docSeed() any {
	parts := []string{"# Tài liệu chung"}
	for i := range docBlocks {
		parts = append(parts, phrase(i, 45))
	}
	return map[string]any{"markdown": strings.Join(parts, "\n\n")}
}

func dashboardSeed() any {
	types := []string{"kpi", "kpi", "kpi", "chart", "table"}
	cards := make([]map[string]any, len(types))
	for i, t := range types {
		cards[i] = map[string]any{"type": t, "x": 0, "y": i * 4, "w": 12, "h": 4, "title": phrase(i, 3)}
	}
	return map[string]any{"cards": cards}
}

func tasksSeed() any {
	cards := make([]map[string]any, taskCards)
	for i := range cards {
		cards[i] = map[string]any{"column": i % 3, "title": phrase(i, 5), "desc": phrase(i+1, 20)}
	}
	return map[string]any{"columns": []map[string]any{{"title": "Cần làm"}, {"title": "Đang làm"}, {"title": "Chờ duyệt"}, {"title": "Xong"}}, "cards": cards}
}
