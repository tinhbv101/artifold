package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

const maxMCPAttachmentBytes = 10 << 20

const attachmentBodyBytes = maxMCPAttachmentBytes/3*4 + 1<<20

type AttachmentsIn struct {
	ID string `json:"id" jsonschema:"page id"`
}

type AttachmentOut struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"content_type"`
	Uploader    string    `json:"uploader"`
	CreatedAt   time.Time `json:"created_at"`
	CanDelete   bool      `json:"can_delete"`
	DownloadURL string    `json:"download_url,omitempty" jsonschema:"opens in a signed-in browser"`
}

type AttachmentsOut struct {
	Attachments []AttachmentOut `json:"attachments"`
}

type AttachmentWriteIn struct {
	ID           string `json:"id" jsonschema:"page id"`
	Action       string `json:"action" jsonschema:"upload or delete"`
	Name         string `json:"name,omitempty" jsonschema:"upload: file name; its extension is corrected to match the content"`
	DataBase64   string `json:"data_base64,omitempty" jsonschema:"upload: file bytes, standard base64, at most 10 MB decoded"`
	AttachmentID int64  `json:"attachment_id,omitempty" jsonschema:"delete: id from attachments"`
}

type AttachmentWriteOut struct {
	Attachment *AttachmentOut `json:"attachment,omitempty"`
}

const attachmentsDesc = "List the files attached to a page you can view: name, size, type, uploader and a download link for the web."

const attachmentWriteDesc = "Attach a file to a page you can edit (action upload: name and data_base64, at most 10 MB; PDF, PNG, JPEG, WebP, GIF, TXT, CSV, MD, DOCX, XLSX, PPTX or ZIP, checked by content), or delete one (action delete: attachment_id; its uploader or an editor). Attachments count against the page owner's storage quota."

func (h *handler) addAttachmentTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "attachments", Description: attachmentsDesc}, h.attachments)
	mcp.AddTool(srv, &mcp.Tool{Name: "attachment_write", Description: attachmentWriteDesc}, h.attachmentWrite)
}

func (h *handler) attachmentOut(a pages.Attachment) AttachmentOut {
	return AttachmentOut{ID: a.ID, Name: a.Name, Size: a.Size, ContentType: a.ContentType, Uploader: a.Uploader, CreatedAt: a.CreatedAt, CanDelete: a.CanDelete,
		DownloadURL: h.appOrigin + "/a/" + a.PageID + "/attachments/" + strconv.FormatInt(a.ID, 10) + "/download"}
}

func (h *handler) attachments(ctx context.Context, req *mcp.CallToolRequest, in AttachmentsIn) (*mcp.CallToolResult, AttachmentsOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, AttachmentsOut{}, toolErr("attachments", err)
	}
	list, err := h.svc.ListAttachments(ctx, u, in.ID)
	if err != nil {
		return nil, AttachmentsOut{}, toolErr("attachments", err)
	}
	out := AttachmentsOut{Attachments: make([]AttachmentOut, len(list))}
	for i, a := range list {
		out.Attachments[i] = h.attachmentOut(a)
	}
	return nil, out, nil
}

func (h *handler) attachmentWrite(ctx context.Context, req *mcp.CallToolRequest, in AttachmentWriteIn) (*mcp.CallToolResult, AttachmentWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, AttachmentWriteOut{}, toolErr("attachment_write", err)
	}
	switch in.Action {
	case "upload":
		if base64.StdEncoding.DecodedLen(len(in.DataBase64)) > maxMCPAttachmentBytes+2 {
			return nil, AttachmentWriteOut{}, fmt.Errorf("%w: data_base64 is over 10 MB; upload bigger files (up to 25 MB) on the web", pages.ErrInvalid)
		}
		data, err := base64.StdEncoding.Strict().DecodeString(in.DataBase64)
		if err != nil {
			return nil, AttachmentWriteOut{}, fmt.Errorf("%w: data_base64 is not valid base64", pages.ErrInvalid)
		}
		if len(data) > maxMCPAttachmentBytes {
			return nil, AttachmentWriteOut{}, fmt.Errorf("%w: data_base64 is over 10 MB; upload bigger files (up to 25 MB) on the web", pages.ErrInvalid)
		}
		a, err := h.svc.AddAttachment(ctx, u, in.ID, in.Name, bytes.NewReader(data))
		if err != nil {
			return nil, AttachmentWriteOut{}, toolErr("attachment_write", err)
		}
		out := h.attachmentOut(a)
		return nil, AttachmentWriteOut{Attachment: &out}, nil
	case "delete":
		if err := h.svc.DeleteAttachment(ctx, u, in.ID, in.AttachmentID); err != nil {
			return nil, AttachmentWriteOut{}, toolErr("attachment_write", err)
		}
		return nil, AttachmentWriteOut{}, nil
	}
	return nil, AttachmentWriteOut{}, fmt.Errorf("%w: action must be upload or delete", pages.ErrInvalid)
}
