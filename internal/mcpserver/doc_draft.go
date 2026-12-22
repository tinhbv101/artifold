package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

const docDraftDesc = "Your own private draft of a document page (edit access needed): nobody else sees it until you publish." +
	" action start copies the document into a new draft (or returns the one you have; one per document, dropped after 30 days unused)," +
	" read returns it, write applies doc_write's block ops (insert, update, delete, move, markdown) to the draft only," +
	" publish merges it into the document as one change: blocks you changed are applied, blocks others changed meanwhile are kept," +
	" and blocks changed on both sides come back in conflicts until you call publish again with picks {block id: {pick: ours|theirs} or {text}};" +
	" pending suggestions on blocks you overwrite are dropped (listed in dropped). discard deletes the draft."

type DocDraftIn struct {
	ID     string                    `json:"id" jsonschema:"page id"`
	Action string                    `json:"action" jsonschema:"start, read, write, publish or discard"`
	Ops    []DocOp                   `json:"ops,omitempty" jsonschema:"write: block ops as in doc_write (no comments or suggestions)"`
	Picks  map[string]live.DraftPick `json:"picks,omitempty" jsonschema:"publish: conflict choices by block id"`
}

type DocDraftOut struct {
	Seq       int64                `json:"seq" jsonschema:"draft version, or the document seq after publish"`
	Blocks    []DocBlockOut        `json:"blocks,omitempty"`
	Markdown  string               `json:"markdown,omitempty"`
	IDs       []string             `json:"ids,omitempty" jsonschema:"write: ids of the blocks it created"`
	Conflicts []live.DraftConflict `json:"conflicts,omitempty" jsonschema:"publish: blocks changed in the draft and the document; nothing was published"`
	Dropped   []string             `json:"dropped,omitempty" jsonschema:"publish: blocks whose pending suggestions were dropped"`
}

func (h *handler) docDraft(ctx context.Context, req *mcp.CallToolRequest, in DocDraftIn) (*mcp.CallToolResult, DocDraftOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DocDraftOut{}, toolErr("doc_draft", err)
	}
	var out DocDraftOut
	switch in.Action {
	case "start", "read":
		d, err := h.boards.DraftRead(ctx, u.ID, in.ID)
		if in.Action == "start" && errors.Is(err, live.ErrNoDraft) {
			d, err = h.boards.DraftStart(ctx, u.ID, in.ID)
		}
		if err != nil {
			return nil, DocDraftOut{}, draftErr(err)
		}
		out = draftOut(d.Seq, d.Records)
	case "write":
		out, err = h.draftWrite(ctx, u.ID, in)
		if err != nil {
			return nil, DocDraftOut{}, draftErr(err)
		}
	case "publish":
		seq, dropped, err := h.boards.DraftPublish(ctx, u.ID, in.ID, in.Picks)
		var ce *live.DraftConflictError
		if errors.As(err, &ce) {
			return nil, DocDraftOut{Conflicts: ce.Conflicts}, nil
		}
		if err != nil {
			return nil, DocDraftOut{}, draftErr(err)
		}
		out = DocDraftOut{Seq: seq, Dropped: dropped}
	case "discard":
		if err := h.boards.DraftDiscard(ctx, u.ID, in.ID); err != nil {
			return nil, DocDraftOut{}, toolErr("doc_draft", err)
		}
	default:
		return nil, DocDraftOut{}, errors.New("action must be start, read, write, publish or discard")
	}
	return nil, out, nil
}

func (h *handler) draftWrite(ctx context.Context, uid int64, in DocDraftIn) (DocDraftOut, error) {
	if len(in.Ops) > maxDocOps {
		return DocDraftOut{}, fmt.Errorf("tối đa %d thao tác mỗi lần — hãy chia nhỏ", maxDocOps)
	}
	ids, err := idGen()
	if err != nil {
		return DocDraftOut{}, err
	}
	var made []string
	var after []doc.Block
	seq, err := h.boards.DraftUpdate(ctx, uid, in.ID, func(recs []live.Record) ([]live.Op, error) {
		e := &docEdit{blocks: doc.Load(recs).Blocks(), threads: map[string]doc.Comment{}, ids: ids}
		for i, o := range in.Ops {
			if o.Comment != nil || o.Reply != nil || o.Resolve != "" || o.Accept != "" || o.Reject != "" {
				return nil, &live.RefusedError{Reason: fmt.Sprintf("thao tác %d: bản nháp chỉ nhận thao tác trên khối", i+1)}
			}
			if err := e.one(o); err != nil {
				return nil, &live.RefusedError{Reason: fmt.Sprintf("thao tác %d: %v", i+1, err)}
			}
		}
		made, after = e.made, e.blocks
		return e.ops, nil
	})
	if err != nil {
		return DocDraftOut{}, err
	}
	out := blocksOut(seq, after)
	out.IDs = made
	return out, nil
}

func draftOut(seq int64, recs []live.Record) DocDraftOut {
	return blocksOut(seq, doc.Load(recs).Blocks())
}

func blocksOut(seq int64, blocks []doc.Block) DocDraftOut {
	out := DocDraftOut{Seq: seq, Blocks: make([]DocBlockOut, 0, len(blocks)), Markdown: doc.ToMarkdown(mcpBlocks(blocks))}
	for _, b := range blocks {
		out.Blocks = append(out.Blocks, docBlockOut(b))
	}
	return out
}

func draftErr(err error) error {
	if errors.Is(err, live.ErrNoDraft) {
		return errors.New("no draft (chưa có bản nháp): call doc_draft with action start")
	}
	return liveErr("doc_draft", doc.Kind.Name, err)
}
