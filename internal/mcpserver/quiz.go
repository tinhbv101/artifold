package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live/form"
)

const (
	quizReadDesc = "Read how a form marks its answers (a quiz). what=key (default) gives the settings and the answer key, what=waiting the answers a person must mark, what=done those marked by hand;" +
		" all three need edit access to the form and a key with write access. what=mine gives your own latest result and tries, for anyone who can view the form. Never pass the answer key on to people who take the quiz."
	quizWriteDesc = "Turn marking on or off and set the whole answer key of a form (edit access needed): on, pass (percent), tries (0: no limit; a limit takes members only), reveal (pass, score or answers; answers needs a limit on tries)," +
		" questions: [{id, points, right?, number?, tolerance?}] for choice, multi, number, text and longtext questions; longtext is marked by hand. Read first and send back its rev; before turning marking on, tell the person which questions conditional lists." +
		" It cannot be combined with approval steps. Answers already marked keep their result; would_change tells how many quiz_mark with again would change."
	quizMarkDesc = "Mark answers of a form (edit access needed): give points {question id: points} to one answer with its rev, both from quiz_read what=waiting;" +
		" or again: true with the rev of the answer key marks every stored answer with the key of now, after the person agreed to change those results."
)

type QuizReadIn struct {
	ID   string `json:"id" jsonschema:"page id of the form"`
	What string `json:"what,omitempty" jsonschema:"key, waiting, done or mine"`
}

type QuizReadOut struct {
	Key    *form.QuizState `json:"key,omitempty"`
	Papers []form.Paper    `json:"papers,omitempty"`
	More   bool            `json:"more,omitempty" jsonschema:"there are more papers than listed"`
	Mine   *form.QuizOwn   `json:"mine,omitempty"`
}

type QuizWriteIn struct {
	ID string `json:"id" jsonschema:"page id of the form"`
	form.Quiz
}

type QuizMarkIn struct {
	ID     string         `json:"id" jsonschema:"page id of the form"`
	Rev    int64          `json:"rev" jsonschema:"rev of the paper, or of the answer key with again"`
	Paper  int64          `json:"paper,omitempty" jsonschema:"id of the answer to mark"`
	Points map[string]int `json:"points,omitempty" jsonschema:"points by question id"`
	Again  bool           `json:"again,omitempty" jsonschema:"mark every stored answer again"`
}

type QuizMarkOut struct {
	Changed int `json:"changed" jsonschema:"results that changed"`
}

func (h *handler) addQuizTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "quiz_read", Description: quizReadDesc}, h.quizRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "quiz_write", Description: quizWriteDesc}, h.quizWrite)
	mcp.AddTool(srv, &mcp.Tool{Name: "quiz_mark", Description: quizMarkDesc}, h.quizMark)
}

func quizErr(tool string, err error) error {
	if errors.Is(err, form.ErrQuizChanged) {
		return errors.New("conflict: it changed since you read it; call quiz_read and retry")
	}
	return toolErr(tool, err)
}

func (h *handler) quizRead(ctx context.Context, req *mcp.CallToolRequest, in QuizReadIn) (*mcp.CallToolResult, QuizReadOut, error) {
	var out QuizReadOut
	if readOnlyKey(req) && in.What != "mine" {
		return nil, out, errors.New("this API key is read-only; the answer key and other people's answers need a key with write access (what=mine works with this one)")
	}
	u, err := h.user(ctx, req)
	if err == nil {
		switch in.What {
		case "", "key":
			var st form.QuizState
			st, err = h.forms.Quiz(ctx, u, in.ID)
			out.Key = &st
		case "waiting", "done":
			out.Papers, out.More, err = h.forms.Papers(ctx, u, in.ID, in.What == "done")
		case "mine":
			var own form.QuizOwn
			own, err = h.forms.OwnResult(ctx, u.ID, in.ID)
			out.Mine = &own
		default:
			return nil, out, errors.New("what must be key, waiting, done or mine")
		}
	}
	if err != nil {
		return nil, QuizReadOut{}, quizErr("quiz_read", err)
	}
	return nil, out, nil
}

func (h *handler) quizWrite(ctx context.Context, req *mcp.CallToolRequest, in QuizWriteIn) (*mcp.CallToolResult, form.QuizState, error) {
	u, err := h.user(ctx, req)
	var st form.QuizState
	if err == nil {
		st, err = h.forms.SaveQuiz(ctx, u, in.ID, in.Quiz)
	}
	if err != nil {
		return nil, form.QuizState{}, quizErr("quiz_write", err)
	}
	return nil, st, nil
}

func (h *handler) quizMark(ctx context.Context, req *mcp.CallToolRequest, in QuizMarkIn) (*mcp.CallToolResult, QuizMarkOut, error) {
	u, err := h.user(ctx, req)
	out := QuizMarkOut{Changed: 1}
	switch {
	case err != nil:
	case in.Again == (in.Paper != 0):
		return nil, QuizMarkOut{}, errors.New("give either paper with points, or again: true")
	case in.Again:
		out.Changed, err = h.forms.MarkAgain(ctx, u, in.ID, in.Rev)
	default:
		err = h.forms.MarkPaper(ctx, u, in.ID, in.Paper, in.Rev, in.Points)
	}
	if err != nil {
		return nil, QuizMarkOut{}, quizErr("quiz_mark", err)
	}
	return nil, out, nil
}
