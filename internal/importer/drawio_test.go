package importer

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
)

const drawioModel = `<mxGraphModel><root>
<mxCell id="0"/><mxCell id="1" parent="0"/>
<mxCell id="pool" value="Quy trình" style="swimlane;horizontal=0;" vertex="1" parent="1"><mxGeometry x="0" y="0" width="600" height="300" as="geometry"/></mxCell>
<mxCell id="lane1" value="Làn A" style="swimlane;horizontal=0;" vertex="1" parent="pool"><mxGeometry x="20" y="0" width="580" height="120" as="geometry"/></mxCell>
<mxCell id="lane2" value="Làn B" style="swimlane;horizontal=0;" vertex="1" parent="pool"><mxGeometry x="20" y="120" width="580" height="180" as="geometry"/></mxCell>
<mxCell id="a" value="&lt;b&gt;Bắt&lt;/b&gt;&lt;br&gt;đầu &amp;amp; xong" style="ellipse;whiteSpace=wrap;html=1;fillColor=#dae8fc;strokeColor=#6c8ebf;" vertex="1" parent="lane1"><mxGeometry x="40" y="30" width="80" height="80" as="geometry"/></mxCell>
<mxCell id="b" value="Duyệt?" style="rhombus;whiteSpace=wrap;html=1;" vertex="1" parent="1"><mxGeometry x="300" y="400" width="100" height="100" as="geometry"/></mxCell>
<mxCell id="c" value="CSDL" style="shape=cylinder3;whiteSpace=wrap;" vertex="1" parent="1"><mxGeometry x="500" y="400" width="60" height="80" as="geometry"/></mxCell>
<mxCell id="d" value="Ghi chú" style="text;html=1;" vertex="1" parent="1"><mxGeometry x="10" y="520" width="120" height="30" as="geometry"/></mxCell>
<mxCell id="e" value="Lạ" style="shape=mxgraph.aws4.lambda;" vertex="1" parent="1"><mxGeometry x="600" y="400" width="50" height="50" as="geometry"/></mxCell>
<mxCell id="f" value="Hộp" style="whiteSpace=wrap;" vertex="1" parent="1"><mxGeometry x="700" y="400" width="50" height="50" as="geometry"/></mxCell>
<mxCell id="g" value="Bo" style="rounded=1;" vertex="1" parent="1"><mxGeometry x="800" y="400" width="50" height="50" as="geometry"/></mxCell>
<mxCell id="e1" value="có" style="edgeStyle=orthogonalEdgeStyle;dashed=1;endArrow=none;" edge="1" parent="1" source="a" target="b"><mxGeometry relative="1" as="geometry"/></mxCell>
<mxCell id="e2" value="" edge="1" parent="1" source="b" target="c"><mxGeometry relative="1" as="geometry"/></mxCell>
<mxCell id="lbl" value="nhãn" style="edgeLabel;" vertex="1" connectable="0" parent="e2"><mxGeometry x="-0.2" relative="1" as="geometry"/></mxCell>
<mxCell id="e3" edge="1" parent="1" source="b"><mxGeometry relative="1" as="geometry"/></mxCell>
<UserObject label="Đối tượng" id="u1"><mxCell style="rounded=0;" vertex="1" parent="1"><mxGeometry x="0" y="600" width="100" height="40" as="geometry"/></mxCell></UserObject>
</root></mxGraphModel>`

func compressDiagram(t *testing.T, xml string) string {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(url.PathEscape(xml))); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

type boardSeed struct {
	Meta struct {
		Title string   `json:"title"`
		Order []string `json:"order"`
	} `json:"meta"`
	Elements map[string]map[string]any `json:"elements"`
}

func TestDrawioPlainAndCompressedDiagrams(t *testing.T) {
	file := `<mxfile host="x"><diagram name="Trang 1" id="d1">` + drawioModel + `</diagram><diagram name="Trang 2" id="d2">` + compressDiagram(t, drawioModel) + `</diagram></mxfile>`
	a := single("Sơ đồ.drawio", []byte(file), DefaultLimits)
	outs, err := convertDrawio(a, "Sơ đồ.drawio", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if len(outs) != 2 || outs[0].title != "Sơ đồ - Trang 1" || outs[1].title != "Sơ đồ - Trang 2" || outs[0].kind != "board" {
		t.Fatalf("outputs %+v", outs)
	}
	for _, o := range outs {
		var s boardSeed
		if err := json.Unmarshal(o.seed, &s); err != nil {
			t.Fatal(err)
		}
		byText := map[string]map[string]any{}
		ids := map[string]string{}
		for id, el := range s.Elements {
			key, _ := el["text"].(string)
			switch el["type"] {
			case "lanes":
				key, _ = el["title"].(string)
			case "arrow":
				key, _ = el["label"].(string)
			}
			byText[key] = el
			ids[key] = id
		}
		check := func(text, field string, want any) {
			t.Helper()
			el, ok := byText[text]
			if !ok {
				t.Fatalf("no element %q in %v", text, s.Elements)
			}
			if got := el[field]; got != want {
				t.Errorf("%q.%s = %v, want %v", text, field, got, want)
			}
		}
		check("Quy trình", "type", "lanes")
		check("Quy trình", "orientation", "horizontal")
		lanes, _ := json.Marshal(byText["Quy trình"]["lanes"])
		if string(lanes) != `[{"size":120,"title":"Làn A"},{"size":180,"title":"Làn B"}]` {
			t.Errorf("lanes %s", lanes)
		}
		check("Bắt\nđầu & xong", "kind", "ellipse")
		check("Bắt\nđầu & xong", "x", 60.0)
		check("Bắt\nđầu & xong", "y", 30.0)
		check("Bắt\nđầu & xong", "color", "#dae8fc")
		check("Bắt\nđầu & xong", "stroke", "#6c8ebf")
		check("Duyệt?", "kind", "diamond")
		check("CSDL", "kind", "cylinder")
		check("Ghi chú", "type", "text")
		check("Lạ", "kind", "rounded")
		check("Hộp", "kind", "rect")
		check("Bo", "kind", "rounded")
		check("Đối tượng", "kind", "rect")
		check("có", "type", "arrow")
		check("có", "from", ids["Bắt\nđầu & xong"])
		check("có", "to", ids["Duyệt?"])
		check("có", "lineStyle", "dashed")
		check("có", "headEnd", "none")
		check("có", "route", "orthogonal")
		var labelled bool
		for _, el := range s.Elements {
			if el["type"] == "arrow" && el["label"] == "nhãn" && el["from"] == ids["Duyệt?"] && el["to"] == ids["CSDL"] {
				labelled = true
			}
		}
		if !labelled {
			t.Errorf("edge label not attached: %v", s.Elements)
		}
		if len(s.Meta.Order) != len(s.Elements) || s.Meta.Order[0] != ids["Quy trình"] {
			t.Errorf("order %v", s.Meta.Order)
		}
		if len(o.skipped) != 1 || !strings.Contains(o.skipped[0].Reason, "mũi tên") {
			t.Errorf("skipped %+v", o.skipped)
		}
	}
}

func TestDrawioCompressedBombIsRefused(t *testing.T) {
	lim := DefaultLimits
	lim.TextFile = 1 << 20
	huge := `<mxGraphModel><root>` + strings.Repeat(`<mxCell id="x"/>`, 200000) + `</root></mxGraphModel>`
	file := `<mxfile><diagram>` + compressDiagram(t, huge) + `</diagram></mxfile>`
	a := single("bomb.drawio", []byte(file), lim)
	if _, err := convertDrawio(a, "bomb.drawio", lim); !errors.Is(err, ErrBomb) {
		t.Fatalf("got %v", err)
	}
}

func TestDrawioManyDiagramsShareTheBudget(t *testing.T) {
	lim := DefaultLimits
	lim.Total = 300 << 10
	one := compressDiagram(t, `<mxGraphModel><root>`+strings.Repeat(`<mxCell id="x"/>`, 6000)+`</root></mxGraphModel>`)
	file := `<mxfile>` + strings.Repeat(`<diagram>`+one+`</diagram>`, 10) + `</mxfile>`
	a := single("many.drawio", []byte(file), lim)
	if _, err := convertDrawio(a, "many.drawio", lim); !errors.Is(err, ErrBomb) {
		t.Fatalf("got %v", err)
	}
	file = `<mxfile>` + strings.Repeat(`<diagram></diagram>`, maxDiagrams+1) + `</mxfile>`
	if _, err := convertDrawio(single("d.drawio", []byte(file), DefaultLimits), "d.drawio", DefaultLimits); !errors.Is(err, errXMLLimit) {
		t.Fatalf("diagram cap: %v", err)
	}
}
