package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/glossary"
	"teampages/internal/pages"
)

const (
	glossaryDesc = "Read the team's glossary: abbreviations and names with their other spellings and a short explanation, those of the whole team and of the workspaces your user belongs to." +
		" Use it to understand or write a page in the team's own words. The app underlines these terms in documents for members; the text of a document never contains the underline or the explanation. workspace_id is left out for a term of the whole team, page_id is a page that says more, shown only when your user can open it."
	glossaryWriteDesc = "Add a glossary term (term and meaning), or change or delete one by id; fields left out stay as they are. Any member adds; only the person who added a term or an administrator changes or deletes it." +
		" At most 1,000 terms in the team, a term or spelling 2 to 80 characters, 10 other spellings, a meaning of up to 500 characters of plain text. A spelling already used in the same place is refused with the term that has it. Ask your user before you add several terms. Returns the term as saved."
)

type GlossaryIn struct {
	Query       string `json:"query,omitempty" jsonschema:"words to look for in terms, spellings and explanations; accents may be left out"`
	WorkspaceID *int64 `json:"workspace_id,omitempty" jsonschema:"only the terms of this workspace; 0 for those of the whole team"`
}

type GlossaryOut struct {
	Terms []glossary.Term `json:"terms"`
}

type GlossaryWriteIn struct {
	ID          int64     `json:"id,omitempty" jsonschema:"the term to change or delete; leave out to add one"`
	Term        *string   `json:"term,omitempty" jsonschema:"as it is written; all capitals matches only in capitals"`
	Spellings   *[]string `json:"spellings,omitempty" jsonschema:"other spellings or the full form; replaces the whole list"`
	Meaning     *string   `json:"meaning,omitempty" jsonschema:"the explanation, plain text"`
	WorkspaceID *int64    `json:"workspace_id,omitempty" jsonschema:"a workspace your user belongs to; 0 or left out for the whole team"`
	PageID      *string   `json:"page_id,omitempty" jsonschema:"a page that says more; empty text removes it, which is refused when your user cannot open the linked page"`
	Delete      bool      `json:"delete,omitempty"`
}

// WithGlossary turns on glossary and glossary_write.
func WithGlossary(s *glossary.Service) Option { return func(h *handler) { h.glossary = s } }

func (h *handler) addGlossaryTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "glossary", Description: glossaryDesc}, h.glossaryRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "glossary_write", Description: glossaryWriteDesc}, h.glossaryWrite)
}

func (h *handler) glossaryRead(ctx context.Context, req *mcp.CallToolRequest, in GlossaryIn) (*mcp.CallToolResult, GlossaryOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, GlossaryOut{}, toolErr("glossary", err)
	}
	list, err := h.glossary.List(ctx, u)
	if err != nil {
		return nil, GlossaryOut{}, toolErr("glossary", err)
	}
	list = slices.DeleteFunc(glossary.Search(list, in.Query), func(t glossary.Term) bool { return in.WorkspaceID != nil && t.WorkspaceID != *in.WorkspaceID })
	return nil, GlossaryOut{list}, nil
}

func (h *handler) glossaryWrite(ctx context.Context, req *mcp.CallToolRequest, in GlossaryWriteIn) (*mcp.CallToolResult, GlossaryOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, GlossaryOut{}, toolErr("glossary_write", err)
	}
	var t glossary.Term
	switch {
	case in.Delete && in.ID == 0, in.ID == 0 && (in.Term == nil || in.Meaning == nil):
		err = fmt.Errorf("%w: give term and meaning for a new term, or id to change or delete one", pages.ErrInvalid)
	case in.Delete:
		if err = h.glossary.Delete(ctx, u, in.ID); err == nil {
			return nil, GlossaryOut{[]glossary.Term{}}, nil
		}
	case in.ID == 0:
		t, err = h.glossary.Add(ctx, u, glossary.Input{Term: *in.Term, Spellings: value(in.Spellings), Meaning: *in.Meaning, Workspace: value(in.WorkspaceID), Page: value(in.PageID)})
	default:
		t, err = h.glossary.Update(ctx, u, in.ID, glossary.Patch{Term: in.Term, Spellings: in.Spellings, Meaning: in.Meaning, Workspace: in.WorkspaceID, Page: in.PageID})
	}
	if errors.Is(err, pages.ErrForbidden) {
		return nil, GlossaryOut{}, errors.New("forbidden: only the person who added this term or an administrator can change it")
	}
	if err != nil {
		return nil, GlossaryOut{}, toolErr("glossary_write", err)
	}
	return nil, GlossaryOut{[]glossary.Term{t}}, nil
}

func value[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}
