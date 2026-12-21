package mcpserver

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/importer"
)

const (
	maxImportBytes  = 20 << 20
	maxImportBase64 = maxImportBytes / 3 * 4
	importBodyBytes = maxImportBase64 + 1<<20
	importWait      = time.Minute
)

const importDesc = "Import a file as new pages you own: Markdown (.md, or a .zip of Markdown with images; folders become folders)," +
	" a Notion export .zip (Markdown pages and CSV databases; links between exported pages point to the new pages)," +
	" Word .docx (headings, lists, bold/italic, links, tables, images), a Confluence HTML export .zip, a draw.io .drawio diagram (one whiteboard per diagram page) or a .csv (a sheet, or a database with as: \"db\")." +
	" Docs become live documents, CSV becomes sheets, draw.io becomes whiteboards. The format is detected from the file." +
	" Send filename and data (base64, at most 20 MB). The import runs in the background; this call waits up to a minute and returns its progress:" +
	" created pages with links and skipped content with reasons. Call again with no data to read the progress of your latest import, or cancel:true to stop it." +
	" One import per user at a time."

type ImportIn struct {
	Filename string `json:"filename,omitempty" jsonschema:"file name with its extension, e.g. notes.zip, report.docx, flow.drawio"`
	Data     string `json:"data,omitempty" jsonschema:"file content as base64, at most 20 MB decoded; leave out to read the progress of your latest import"`
	Cancel   bool   `json:"cancel,omitempty" jsonschema:"stop your running import; pages already created stay"`
	As       string `json:"as,omitempty" jsonschema:"db: import a single .csv as a database (Notion-like) instead of a sheet"`
}

func importErr(err error) error {
	status, msg := importer.Message(err)
	if status == http.StatusInternalServerError {
		return toolErr("import", err)
	}
	return errors.New(msg)
}

func (h *handler) importFile(ctx context.Context, req *mcp.CallToolRequest, in ImportIn) (*mcp.CallToolResult, importer.Status, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, importer.Status{}, toolErr("import", err)
	}
	var st importer.Status
	switch {
	case in.Cancel:
		st, err = h.importer.Cancel(u.ID)
	case in.Data == "":
		st, err = h.importer.Status(u.ID)
	default:
		if len(in.Data) > maxImportBase64+4 {
			return nil, st, fmt.Errorf("tệp quá lớn: tối đa %d MB", maxImportBytes>>20)
		}
		data, derr := base64.StdEncoding.DecodeString(in.Data)
		if derr != nil {
			return nil, st, errors.New("data phải là base64 hợp lệ")
		}
		if len(data) > maxImportBytes {
			return nil, st, fmt.Errorf("tệp quá lớn: tối đa %d MB", maxImportBytes>>20)
		}
		if _, err = h.importer.StartAs(u, in.Filename, data, in.As); err == nil {
			wctx, cancel := context.WithTimeout(ctx, importWait)
			defer cancel()
			st, err = h.importer.Wait(wctx, u.ID)
		}
	}
	if err != nil {
		return nil, st, importErr(err)
	}
	return nil, st, nil
}
