package pages

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

var (
	pdfBytes  = []byte("%PDF-1.4\n1 0 obj<<>>endobj\ntrailer<<>>\n%%EOF\n")
	pngBytes  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	jpegBytes = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01")
	gifBytes  = []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
	webpBytes = []byte("RIFF\x24\x00\x00\x00WEBPVP8 \x18\x00\x00\x00")
)

func zipWith(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, n := range names {
		w, err := zw.Create(n)
		must(t, err)
		_, err = w.Write([]byte("x"))
		must(t, err)
	}
	must(t, zw.Close())
	return b.Bytes()
}

func detect(t *testing.T, name string, data []byte) (string, string, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "f")
	must(t, os.WriteFile(f, data, 0o600))
	return detectAttachment(f, name)
}

func TestDetectAttachment(t *testing.T) {
	docx := zipWith(t, "[Content_Types].xml", "word/document.xml")
	xlsx := zipWith(t, "[Content_Types].xml", "xl/workbook.xml")
	pptx := zipWith(t, "[Content_Types].xml", "ppt/presentation.xml")
	plainZip := zipWith(t, "a.txt")
	ok := []struct {
		name     string
		data     []byte
		wantType string
		wantName string
	}{
		{"a.pdf", pdfBytes, "application/pdf", "a.pdf"},
		{"scan.PDF", pdfBytes, "application/pdf", "scan.PDF"},
		{"evil.html", pngBytes, "image/png", "evil.html.png"},
		{"photo.jpg", jpegBytes, "image/jpeg", "photo.jpg"},
		{"photo.jpeg", jpegBytes, "image/jpeg", "photo.jpeg"},
		{"anim.gif", gifBytes, "image/gif", "anim.gif"},
		{"p.webp", webpBytes, "image/webp", "p.webp"},
		{"notes.txt", []byte("xin chào\nthế giới"), "text/plain", "notes.txt"},
		{"data.csv", []byte("a,b\n1,2\n"), "text/csv", "data.csv"},
		{"README.MD", []byte("# Ghi chú\n- một"), "text/markdown", "README.MD"},
		{"report.docx", docx, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "report.docx"},
		{"report.zip", docx, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "report.zip.docx"},
		{"book.xlsx", xlsx, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "book.xlsx"},
		{"deck.pptx", pptx, "application/vnd.openxmlformats-officedocument.presentationml.presentation", "deck.pptx"},
		{"fake.docx", plainZip, "application/zip", "fake.docx.zip"},
		{"bundle.zip", plainZip, "application/zip", "bundle.zip"},
	}
	for _, c := range ok {
		ct, name, err := detect(t, c.name, c.data)
		if err != nil || ct != c.wantType || name != c.wantName {
			t.Errorf("%s: got %q %q %v, want %q %q", c.name, ct, name, err, c.wantType, c.wantName)
		}
	}
	bad := []struct {
		name string
		data []byte
	}{
		{"page.html", []byte("<!doctype html><script>alert(1)</script>")},
		{"page.txt", []byte("<html><body>x</body></html>")},
		{"img.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)},
		{"img.txt", []byte("  \n<svg onload=alert(1)>")},
		{"bom.txt", []byte("\xef\xbb\xbf<script>alert(1)</script>")},
		{"x.txt", []byte("hello <script>alert(1)</script>")},
		{"setup.exe", []byte("MZ\x90\x00\x03\x00\x00\x00")},
		{"prog.txt", []byte("MZ\x90\x00\x03\x00\x00\x00")},
		{"a.out", []byte("\x7fELF\x02\x01\x01\x00")},
		{"mac.bin", []byte("\xcf\xfa\xed\xfe\x07\x00\x00\x01")},
		{"run.txt", []byte("#!/bin/sh\nrm -rf /\n")},
		{"notes.md", []byte("<html><body>x</body></html>")},
		{"notes.log", []byte("# title\n")},
		{"blob.bin", []byte{0, 1, 2, 3, 4, 5}},
		{"data.xml", []byte("<?xml version=\"1.0\"?><a/>")},
	}
	for _, c := range bad {
		if ct, _, err := detect(t, c.name, c.data); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %q %v, want refused", c.name, ct, err)
		}
	}
}

type attEnv struct {
	*env
	owner, editor, viewer, stranger auth.User
	page                            Page
}

func newAttEnv(t *testing.T) attEnv {
	e := newEnv(t)
	ctx := context.Background()
	a := attEnv{env: e, owner: e.user(t, "owner@x.com"), editor: e.user(t, "editor@x.com"), viewer: e.user(t, "viewer@x.com"), stranger: e.user(t, "stranger@x.com")}
	a.page = e.create(t, a.owner, "p")
	must(t, e.svc.SetShare(ctx, a.owner, a.page.ID, a.editor.Email, RoleEdit))
	must(t, e.svc.SetShare(ctx, a.owner, a.page.ID, a.viewer.Email, RoleView))
	return a
}

func (a attEnv) add(t *testing.T, u auth.User, name string, data []byte) Attachment {
	t.Helper()
	at, err := a.svc.AddAttachment(context.Background(), u, a.page.ID, name, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("AddAttachment: %v", err)
	}
	return at
}

func TestAttachmentLifecycle(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	at := a.add(t, a.editor, "../../báo cáo.pdf", pdfBytes)
	if at.Name != "báo cáo.pdf" || at.Size != int64(len(pdfBytes)) || at.ContentType != "application/pdf" || at.UploaderID != a.editor.ID {
		t.Fatalf("attachment = %+v", at)
	}
	stored := filepath.Join(a.dataDir, "pages", a.page.ID, "attachments", "1")
	if b, err := os.ReadFile(stored); err != nil || !bytes.Equal(b, pdfBytes) {
		t.Fatalf("stored file = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(a.dataDir, "pages", a.page.ID, "1", "báo cáo.pdf")); err == nil {
		t.Error("attachment written into the version dir")
	}
	if _, err := a.svc.AddAttachment(ctx, a.viewer, a.page.ID, "x.pdf", bytes.NewReader(pdfBytes)); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer upload = %v, want ErrForbidden", err)
	}
	if _, err := a.svc.AddAttachment(ctx, a.stranger, a.page.ID, "x.pdf", bytes.NewReader(pdfBytes)); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger upload = %v, want ErrNotFound", err)
	}
	list, err := a.svc.ListAttachments(ctx, a.viewer, a.page.ID)
	if err != nil || len(list) != 1 || list[0].ID != at.ID || list[0].CanDelete || list[0].Uploader == "" {
		t.Fatalf("viewer list = %+v, %v", list, err)
	}
	if _, err := a.svc.ListAttachments(ctx, a.stranger, a.page.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger list = %v", err)
	}
	if err := a.svc.DeleteAttachment(ctx, a.viewer, a.page.ID, at.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer delete = %v, want ErrForbidden", err)
	}
	must(t, a.svc.SetShare(ctx, a.owner, a.page.ID, a.editor.Email, RoleView))
	list, _ = a.svc.ListAttachments(ctx, a.editor, a.page.ID)
	if len(list) != 1 || !list[0].CanDelete {
		t.Errorf("uploader demoted to viewer cannot delete own: %+v", list)
	}
	must(t, a.svc.DeleteAttachment(ctx, a.editor, a.page.ID, at.ID))
	if _, err := os.Stat(stored); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("file kept after delete: %v", err)
	}
	if err := a.svc.DeleteAttachment(ctx, a.owner, a.page.ID, at.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete = %v", err)
	}
	other := a.add(t, a.owner, "a.png", pngBytes)
	q := a.env.create(t, a.owner, "q")
	if err := a.svc.DeleteAttachment(ctx, a.owner, q.ID, other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete through another page = %v", err)
	}
}

func TestAttachmentSizeCapStreams(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	r := &countingReader{r: io.MultiReader(bytes.NewReader(pdfBytes), zeros{}), limit: MaxAttachmentBytes + 10<<20}
	_, err := a.svc.AddAttachment(ctx, a.owner, a.page.ID, "big.pdf", r)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "25 MB") {
		t.Fatalf("oversized = %v", err)
	}
	if r.n > MaxAttachmentBytes+1 {
		t.Errorf("read %d bytes, want the cap to stop at %d", r.n, MaxAttachmentBytes+1)
	}
	left, _ := os.ReadDir(filepath.Join(a.dataDir, "pages", a.page.ID, "attachments"))
	if len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
	exact := append(append([]byte{}, pdfBytes...), make([]byte, MaxAttachmentBytes-len(pdfBytes))...)
	if _, err := a.svc.AddAttachment(ctx, a.owner, a.page.ID, "max.pdf", bytes.NewReader(exact)); err != nil {
		t.Errorf("exactly 25 MB = %v", err)
	}
	if _, err := a.svc.AddAttachment(ctx, a.owner, a.page.ID, "empty.txt", bytes.NewReader(nil)); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty = %v", err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

type countingReader struct {
	r        io.Reader
	n, limit int
}

func (c *countingReader) Read(p []byte) (int, error) {
	if c.n >= c.limit {
		return 0, io.EOF
	}
	n, err := c.r.Read(p[:min(len(p), c.limit-c.n)])
	c.n += n
	return n, err
}

func TestAttachmentQuota(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	admin := a.user(t, "admin@example.com")
	before, err := a.svc.Usage(ctx, a.owner.ID)
	must(t, err)
	a.add(t, a.editor, "a.png", pngBytes)
	after, _ := a.svc.Usage(ctx, a.owner.ID)
	if after != before+int64(len(pngBytes)) {
		t.Fatalf("usage %d -> %d, want +%d charged to the page owner", before, after, len(pngBytes))
	}
	must(t, a.svc.SetQuota(ctx, admin, a.owner.ID, after+10))
	_, err = a.svc.AddAttachment(ctx, a.editor, a.page.ID, "b.pdf", bytes.NewReader(pdfBytes))
	if !errors.Is(err, ErrQuota) {
		t.Fatalf("over quota = %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(a.dataDir, "pages", a.page.ID, "attachments")); len(left) != 1 {
		t.Errorf("refused upload left files: %v", left)
	}
}

func TestOpenAttachmentAccess(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	at := a.add(t, a.owner, "a.pdf", pdfBytes)
	open := func(v AttachmentViewer, page string, id int64) error {
		_, f, err := a.svc.OpenAttachment(ctx, v, page, id)
		if f != nil {
			f.Close()
		}
		return err
	}
	if err := open(AttachmentViewer{UserID: a.viewer.ID}, a.page.ID, at.ID); err != nil {
		t.Errorf("viewer = %v", err)
	}
	if err := open(AttachmentViewer{UserID: a.stranger.ID}, a.page.ID, at.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger = %v", err)
	}
	a.realClock()
	g := a.guest(t, "guest@y.com")
	if err := open(AttachmentViewer{UserID: g.ID}, a.page.ID, at.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("uninvited guest = %v", err)
	}
	must(t, a.svc.InviteGuest(ctx, a.owner, a.page.ID, g.Email, "view", time.Now().Add(time.Hour)))
	if err := open(AttachmentViewer{UserID: g.ID}, a.page.ID, at.ID); err != nil {
		t.Errorf("invited guest = %v", err)
	}
	if err := open(AttachmentViewer{Public: true}, a.page.ID, at.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("public without owner opt-in = %v", err)
	}
	if err := a.svc.SetAttachmentsPublic(ctx, a.editor, a.page.ID, true); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor opt-in = %v", err)
	}
	must(t, a.svc.SetAttachmentsPublic(ctx, a.owner, a.page.ID, true))
	if on, err := a.svc.AttachmentsPublic(ctx, a.page.ID); err != nil || !on {
		t.Errorf("AttachmentsPublic = %v, %v", on, err)
	}
	if err := open(AttachmentViewer{Public: true}, a.page.ID, at.ID); err != nil {
		t.Errorf("public with opt-in = %v", err)
	}
	q := a.create(t, a.owner, "q")
	if err := open(AttachmentViewer{UserID: a.owner.ID}, q.ID, at.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("attachment through another page = %v", err)
	}
	must(t, a.svc.Delete(ctx, a.owner, a.page.ID))
	if err := open(AttachmentViewer{UserID: a.owner.ID}, a.page.ID, at.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("trashed page = %v", err)
	}
	if err := open(AttachmentViewer{Public: true}, a.page.ID, at.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("public on trashed page = %v", err)
	}
}

func TestAttachmentPurgeRemovesFiles(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	a.add(t, a.owner, "a.pdf", pdfBytes)
	must(t, a.svc.Delete(ctx, a.owner, a.page.ID))
	a.clock.add(time.Hour)
	if _, err := a.svc.PurgeTrash(ctx, a.clock.now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.dataDir, "pages", a.page.ID, "attachments")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("attachment dir kept after purge: %v", err)
	}
}

func TestAttachmentComments(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	at := a.add(t, a.owner, "a.pdf", pdfBytes)
	var fired []AttachmentComment
	var parts [][]int64
	a.svc.OnAttachmentComment(func(pageID string, actor auth.User, c AttachmentComment, participants []int64) {
		if pageID != a.page.ID || actor.ID != c.UserID {
			t.Errorf("hook page %s actor %d for %+v", pageID, actor.ID, c)
		}
		fired = append(fired, c)
		parts = append(parts, participants)
	})
	root, err := a.svc.AddAttachmentComment(ctx, a.viewer.ID, a.page.ID, at.ID, AttachmentCommentIn{PageNo: 2, X: 0.1, Y: 0.2, W: 0.3, H: 0.1, Body: " xem chỗ này @owner "})
	if err != nil {
		t.Fatal(err)
	}
	if root.UserID != a.viewer.ID || root.Author != a.viewer.Name || root.Body != "xem chỗ này @owner" || root.PageNo != 2 {
		t.Fatalf("root = %+v", root)
	}
	reply, err := a.svc.AddAttachmentComment(ctx, a.editor.ID, a.page.ID, at.ID, AttachmentCommentIn{ParentID: root.ID, PageNo: 9, X: 0.9, Body: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if reply.PageNo != 2 || reply.X != 0.1 || reply.W != 0.3 || reply.ParentID != root.ID {
		t.Errorf("reply does not take the root's pin: %+v", reply)
	}
	if len(fired) != 2 || len(parts[1]) != 1 || parts[1][0] != a.viewer.ID {
		t.Errorf("hook participants = %v", parts)
	}
	bad := []AttachmentCommentIn{
		{PageNo: 1, X: 0.1, Y: 0.1, W: 0.1, H: 0.1, Body: "  "},
		{PageNo: 1, X: 0.1, Y: 0.1, W: 0.1, H: 0.1, Body: strings.Repeat("x", 2001)},
		{PageNo: 0, X: 0.1, Y: 0.1, W: 0.1, H: 0.1, Body: "x"},
		{PageNo: 1, X: -0.1, Y: 0.1, W: 0.1, H: 0.1, Body: "x"},
		{PageNo: 1, X: 0.95, Y: 0.1, W: 0.1, H: 0.1, Body: "x"},
		{PageNo: 1, X: 0.1, Y: 0.1, W: 0, H: 0.1, Body: "x"},
		{ParentID: reply.ID, Body: "reply to a reply"},
		{ParentID: 999, Body: "no parent"},
	}
	for _, in := range bad {
		if _, err := a.svc.AddAttachmentComment(ctx, a.viewer.ID, a.page.ID, at.ID, in); !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrNotFound) {
			t.Errorf("%+v = %v, want refused", in, err)
		}
	}
	if _, err := a.svc.AddAttachmentComment(ctx, a.stranger.ID, a.page.ID, at.ID, AttachmentCommentIn{PageNo: 1, W: 0.1, H: 0.1, Body: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger comment = %v", err)
	}
	a.realClock()
	g := a.guest(t, "guest@y.com")
	must(t, a.svc.InviteGuest(ctx, a.owner, a.page.ID, g.Email, "view", time.Now().Add(time.Hour)))
	if _, err := a.svc.AddAttachmentComment(ctx, g.ID, a.page.ID, at.ID, AttachmentCommentIn{PageNo: 1, W: 0.1, H: 0.1, Body: "x"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("view-only guest comment = %v", err)
	}
	other := a.add(t, a.owner, "b.png", pngBytes)
	if _, err := a.svc.AddAttachmentComment(ctx, a.viewer.ID, a.page.ID, other.ID, AttachmentCommentIn{ParentID: root.ID, Body: "cross"}); !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrInvalid) {
		t.Errorf("reply across attachments = %v", err)
	}
	list, err := a.svc.AttachmentComments(ctx, a.viewer.ID, a.page.ID, at.ID)
	if err != nil || len(list) != 2 || !list[0].Mine || list[1].Mine || !list[0].CanDelete || list[1].CanDelete {
		t.Fatalf("viewer list = %+v, %v", list, err)
	}
	if _, err := a.svc.AttachmentComments(ctx, a.stranger.ID, a.page.ID, at.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger list = %v", err)
	}
	if err := a.svc.DeleteAttachmentComment(ctx, a.viewer.ID, a.page.ID, at.ID, reply.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("viewer deletes another's = %v", err)
	}
	must(t, a.svc.DeleteAttachmentComment(ctx, a.owner.ID, a.page.ID, at.ID, root.ID))
	if list, _ := a.svc.AttachmentComments(ctx, a.owner.ID, a.page.ID, at.ID); len(list) != 0 {
		t.Errorf("thread kept after root delete: %+v", list)
	}
}
