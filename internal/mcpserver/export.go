package mcpserver

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/export"
)

// previewSide keeps the image within what MCP clients accept and Claude can see.
const previewSide = 1568

const exportDesc = "Export a page's current version you can view. png returns a preview image (at most 1568 px on the long side) plus the web link to the full-size file;" +
	" pdf returns only the web download link, which needs the user's login. Plain pages: pdf, png. Whiteboards and sheets: png." +
	" Designs: pdf (the slides, in canvas order) or png of one artboard (artboard = its id from design_read)."

type ExportIn struct {
	ID       string `json:"id" jsonschema:"page id"`
	Format   string `json:"format" jsonschema:"pdf or png"`
	Artboard string `json:"artboard,omitempty" jsonschema:"design pages, png only: artboard id from design_read"`
}

type ExportOut struct {
	URL string `json:"url" jsonschema:"web download link; needs the user's login"`
}

// exportErr maps an export error to the same short message the web shows; details are only logged.
func exportErr(err error) error {
	status, msg := export.Message(err)
	if status == http.StatusInternalServerError {
		log.Printf("mcp export: %v", err)
	}
	return errors.New(msg)
}

func (h *handler) export(ctx context.Context, req *mcp.CallToolRequest, in ExportIn) (*mcp.CallToolResult, ExportOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, ExportOut{}, toolErr("export", err)
	}
	link := h.appOrigin + "/a/" + url.PathEscape(in.ID) + "/export." + url.PathEscape(in.Format)
	if in.Artboard != "" {
		link += "?artboard=" + url.QueryEscape(in.Artboard)
	}
	if in.Format == "pdf" {
		// No render: a PDF is too large for a tool result, so only the link goes back.
		if err := h.exp.Check(ctx, u.ID, in.ID, in.Format, in.Artboard); err != nil {
			return nil, ExportOut{}, exportErr(err)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Download the PDF: " + link}}}, ExportOut{URL: link}, nil
	}
	res, err := h.exp.Export(ctx, u.ID, in.ID, in.Format, in.Artboard)
	if err != nil {
		return nil, ExportOut{}, exportErr(err)
	}
	img, err := export.Preview(res.Data, previewSide)
	if err != nil {
		return nil, ExportOut{}, exportErr(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{Data: img, MIMEType: "image/jpeg"},
		&mcp.TextContent{Text: "Preview above; full-size PNG: " + link},
	}}, ExportOut{URL: link}, nil
}
