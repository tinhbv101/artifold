package mcpserver

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"

	"teampages/internal/apikey"
)

func TestMCP_Attachments(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	var page PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Trang", Files: site("x")}, &page)
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4\n%%EOF\n"))

	var up AttachmentWriteOut
	mustCall(t, a, "attachment_write", AttachmentWriteIn{ID: page.ID, Action: "upload", Name: "báo cáo.pdf", DataBase64: pdf}, &up)
	if up.Attachment == nil || up.Attachment.Name != "báo cáo.pdf" || up.Attachment.ContentType != "application/pdf" || up.Attachment.Size != 15 {
		t.Fatalf("upload = %+v", up)
	}
	if msg := call(t, a, "attachment_write", AttachmentWriteIn{ID: page.ID, Action: "upload", Name: "x.html", DataBase64: base64.StdEncoding.EncodeToString([]byte("<html><script>1</script>"))}, nil); !strings.Contains(msg, "chỉ nhận") {
		t.Errorf("html upload = %q", msg)
	}
	if msg := call(t, a, "attachment_write", AttachmentWriteIn{ID: page.ID, Action: "upload", Name: "x.pdf", DataBase64: "%%%"}, nil); msg == "" {
		t.Error("bad base64 accepted")
	}
	big := base64.StdEncoding.EncodeToString(append([]byte("%PDF-1.4\n"), make([]byte, maxMCPAttachmentBytes)...))
	if msg := call(t, a, "attachment_write", AttachmentWriteIn{ID: page.ID, Action: "upload", Name: "big.pdf", DataBase64: big}, nil); !strings.Contains(msg, "10 MB") {
		t.Errorf("over 10 MB = %q", msg)
	}
	if msg := call(t, b, "attachments", AttachmentsIn{ID: page.ID}, nil); msg != "not found" {
		t.Errorf("stranger list = %q", msg)
	}
	mustCall(t, a, "share", ShareIn{ID: page.ID, Email: "b@example.com", Role: "view"}, nil)
	var list AttachmentsOut
	mustCall(t, b, "attachments", AttachmentsIn{ID: page.ID}, &list)
	if len(list.Attachments) != 1 || list.Attachments[0].CanDelete || !strings.HasSuffix(list.Attachments[0].DownloadURL, "/attachments/"+strconv.FormatInt(up.Attachment.ID, 10)+"/download") {
		t.Fatalf("list = %+v", list)
	}
	if msg := call(t, b, "attachment_write", AttachmentWriteIn{ID: page.ID, Action: "delete", AttachmentID: up.Attachment.ID}, nil); msg == "" {
		t.Error("viewer deleted")
	}
	if msg := call(t, a, "attachment_write", AttachmentWriteIn{ID: page.ID, Action: "rename"}, nil); !strings.Contains(msg, "action") {
		t.Errorf("bad action = %q", msg)
	}
	mustCall(t, a, "attachment_write", AttachmentWriteIn{ID: page.ID, Action: "delete", AttachmentID: up.Attachment.ID}, nil)
	mustCall(t, a, "attachments", AttachmentsIn{ID: page.ID}, &list)
	if len(list.Attachments) != 0 {
		t.Errorf("after delete = %+v", list)
	}

	read := e.session(t, e.scopedKey(t, "r@example.com", apikey.ScopeRead))
	if msg := call(t, read, "attachment_write", AttachmentWriteIn{ID: page.ID, Action: "upload", Name: "x.pdf", DataBase64: pdf}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("read key upload = %q", msg)
	}
}
