package mcpserver

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/thumbs"
)

// fakeCapture returns a 2000x1000 PNG and counts calls.
type fakeCapture struct {
	mu sync.Mutex
	n  int
}

func (f *fakeCapture) Capture(context.Context, string, thumbs.Shot) ([]byte, error) {
	f.mu.Lock()
	f.n++
	f.mu.Unlock()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2000, 1000))); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (f *fakeCapture) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func callRaw(t *testing.T, cs *mcp.ClientSession, args ExportIn) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "export", Arguments: args})
	if err != nil {
		t.Fatalf("CallTool export: %v", err)
	}
	return res
}

func texts(res *mcp.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

func TestMCPExportPNG(t *testing.T) {
	e := newEnv(t)
	_, _, vKey, id := sharedPage(t, e)
	res := callRaw(t, e.session(t, vKey), ExportIn{ID: id, Format: "png"})
	if res.IsError {
		t.Fatalf("export: %s", texts(res))
	}
	var img *mcp.ImageContent
	for _, c := range res.Content {
		if ic, ok := c.(*mcp.ImageContent); ok {
			img = ic
		}
	}
	if img == nil || img.MIMEType != "image/jpeg" {
		t.Fatalf("no jpeg image content: %+v", res.Content)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(img.Data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if max(cfg.Width, cfg.Height) > 1568 {
		t.Errorf("preview %dx%d, long side over 1568", cfg.Width, cfg.Height)
	}
	if want := appOrigin + "/a/" + id + "/export.png"; !strings.Contains(texts(res), want) {
		t.Errorf("text %q lacks %s", texts(res), want)
	}
}

func TestMCPExportArtboardLink(t *testing.T) {
	e := newEnv(t)
	_, _, vKey, id := designPage(t, e)
	cs := e.session(t, vKey)
	dRead(t, cs, DesignReadIn{ID: id}) // seeds the design
	res := callRaw(t, cs, ExportIn{ID: id, Format: "png", Artboard: "a1"})
	if res.IsError {
		t.Fatalf("export: %s", texts(res))
	}
	if want := appOrigin + "/a/" + id + "/export.png?artboard=a1"; !strings.Contains(texts(res), want) {
		t.Errorf("text %q lacks %s", texts(res), want)
	}
	if msg := call(t, cs, "export", ExportIn{ID: id, Format: "png"}, nil); msg == "" {
		t.Error("design png without artboard succeeded")
	}
}

func TestMCPExportPDFLinkOnly(t *testing.T) {
	e := newEnv(t)
	_, _, vKey, id := sharedPage(t, e)
	res := callRaw(t, e.session(t, vKey), ExportIn{ID: id, Format: "pdf"})
	if res.IsError {
		t.Fatalf("export: %s", texts(res))
	}
	if want := appOrigin + "/a/" + id + "/export.pdf"; !strings.Contains(texts(res), want) {
		t.Errorf("text %q lacks %s", texts(res), want)
	}
	if n := e.cap.count(); n != 0 {
		t.Errorf("pdf captured %d times", n)
	}
}

func TestMCPExportNeedsAccess(t *testing.T) {
	e := newEnv(t)
	_, _, _, id := sharedPage(t, e)
	_, sKey := e.user(t, "stranger@example.test")
	cs := e.session(t, sKey)
	for _, f := range []string{"pdf", "png"} {
		if msg := call(t, cs, "export", ExportIn{ID: id, Format: f}, nil); !strings.Contains(msg, "Không tìm thấy trang") {
			t.Errorf("%s: stranger got %q", f, msg)
		}
	}
	if n := e.cap.count(); n != 0 {
		t.Errorf("captured %d times for a stranger", n)
	}
}

// designPage seeds one web artboard, so its PDF has no slides.
func TestMCPExportPDFNoSlides(t *testing.T) {
	e := newEnv(t)
	_, _, vKey, id := designPage(t, e)
	cs := e.session(t, vKey)
	dRead(t, cs, DesignReadIn{ID: id})
	if msg := call(t, cs, "export", ExportIn{ID: id, Format: "pdf"}, nil); !strings.Contains(msg, "Không có slide nào") {
		t.Errorf("no slides: %q", msg)
	}
	if n := e.cap.count(); n != 0 {
		t.Errorf("captured %d times", n)
	}
}
