package runtimes

import "testing"

func TestEveryNameHasContentType(t *testing.T) {
	for _, n := range Names() {
		if ct := contentType(n); ct == "application/octet-stream" {
			t.Errorf("%s: no pinned Content-Type", n)
		}
	}
	if ct := contentType("x.bin"); ct != "application/octet-stream" {
		t.Errorf("unknown extension: %q", ct)
	}
}

func TestDataRuntimeNames(t *testing.T) {
	for _, n := range []string{"d3@7.js", "dash@1.js", "dash@1.css"} {
		if _, ok := byName[n]; !ok {
			t.Errorf("%s not served", n)
		}
	}
}

func TestDocsRuntimeNames(t *testing.T) {
	for _, n := range []string{"docs@1.js", "docs@1.css"} {
		if _, ok := byName[n]; !ok {
			t.Errorf("%s not served", n)
		}
	}
}

func TestSlidesRuntimeNames(t *testing.T) {
	for _, n := range []string{"slides@1.js", "slides@1.css"} {
		if _, ok := byName[n]; !ok {
			t.Errorf("%s not served", n)
		}
	}
}

func TestWhiteboardRuntimeNames(t *testing.T) {
	names := []string{"whiteboard@1.js", "whiteboard@1.css"}
	for _, p := range []string{"model", "geometry", "draw", "board", "ui", "gestures", "live"} {
		names = append(names, "whiteboard-core-"+p+"@1.js")
	}
	for _, m := range []string{"shapes", "lines", "images", "props", "layout", "nav", "library", "stencils", "connectors", "records", "sequence", "diagram-parse", "mermaid", "export", "comments", "follow", "retro", "links", "present"} {
		names = append(names, "whiteboard-"+m+"@1.js", "whiteboard-"+m+"@1.css")
	}
	for _, n := range names {
		if _, ok := byName[n]; !ok {
			t.Errorf("%s not served", n)
		}
	}
}

func TestSheetRuntimeNames(t *testing.T) {
	for _, n := range []string{"live@1.js", "sheet-engine@1.js", "sheet-edit@1.js", "sheet-extras@1.js", "sheet@1.js", "sheet@1.css"} {
		if _, ok := byName[n]; !ok {
			t.Errorf("%s not served", n)
		}
	}
}

func TestDesignRuntimeNames(t *testing.T) {
	for _, n := range []string{"live@1.js", "design-edit@1.js", "design-comments@1.js", "design-text@1.js", "design@1.js", "design@1.css"} {
		if _, ok := byName[n]; !ok {
			t.Errorf("%s not served", n)
		}
	}
}

func TestPageEmbedRuntimeName(t *testing.T) {
	if _, ok := byName["page-embed@1.js"]; !ok {
		t.Error("page-embed@1.js not served")
	}
}

func TestAttachViewerRuntimeNames(t *testing.T) {
	for _, n := range []string{"attach-viewer@1.js", "attach-viewer@1.css", "pdfjs@6.5.438.mjs", "pdfjs-worker@6.5.438.mjs"} {
		if _, ok := byName[n]; !ok {
			t.Errorf("%s not served", n)
		}
	}
	if ct := contentType("pdfjs@6.5.438.mjs"); ct != "text/javascript; charset=utf-8" {
		t.Errorf(".mjs Content-Type = %q", ct)
	}
}
