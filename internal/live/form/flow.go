package form

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	ModeAny = "any"
	ModeAll = "all"

	MaxSteps         = 5
	MaxApprovers     = 10
	MaxStepNameRunes = 100
)

// Step is one approval step of a form: any or all of Approvers must approve.
type Step struct {
	Name      string  `json:"name,omitempty"`
	Mode      string  `json:"mode"`
	Approvers []int64 `json:"approvers"`
}

// Flow is a form's approval settings; no steps means that responses need no approval.
type Flow struct {
	AllowSelf bool
	Steps     []Step
}

func (s *Service) flow(ctx context.Context, formID string) (Flow, error) {
	var f Flow
	var steps string
	err := s.db.QueryRowContext(ctx, `SELECT allow_self, steps FROM form_flows WHERE form_id = ?`, formID).Scan(&f.AllowSelf, &steps)
	if errors.Is(err, sql.ErrNoRows) {
		return Flow{}, nil
	}
	if err != nil {
		return Flow{}, err
	}
	return f, json.Unmarshal([]byte(steps), &f.Steps)
}

func (s *Service) owned(ctx context.Context, u auth.User, formID string) (pages.Page, error) {
	p, err := s.pages.Access(ctx, u.ID, formID)
	switch {
	case err != nil:
		return p, err
	case p.LiveKind != Kind.Name || u.External:
		return p, pages.ErrNotFound
	case p.MyRole != pages.RoleOwner:
		return p, pages.ErrForbidden
	}
	return p, nil
}

// members are the people who may approve on a form: members, not guests, who can view it now.
func (s *Service) members(ctx context.Context, formID string) ([]auth.User, error) {
	viewers, err := s.pages.Viewers(ctx, formID)
	return slices.DeleteFunc(viewers, func(u auth.User) bool { return u.External }), err
}

func among(list []auth.User, id int64) bool {
	return slices.ContainsFunc(list, func(u auth.User) bool { return u.ID == id })
}

// Flow returns a form's approval settings and the members who may be named as approvers; owner only.
func (s *Service) Flow(ctx context.Context, u auth.User, formID string) (Flow, []auth.User, error) {
	if _, err := s.owned(ctx, u, formID); err != nil {
		return Flow{}, nil, err
	}
	f, err := s.flow(ctx, formID)
	if err != nil {
		return Flow{}, nil, err
	}
	list, err := s.members(ctx, formID)
	return f, list, err
}

func invalid(text string, args ...any) error { return i18n.Wrap(pages.ErrInvalid, text, args...) }

func (s *Service) cleanFlow(ctx context.Context, formID string, f Flow) (Flow, error) {
	if len(f.Steps) > MaxSteps {
		return f, invalid("biểu mẫu có tối đa {0} bước duyệt", MaxSteps)
	}
	list, err := s.members(ctx, formID)
	if err != nil {
		return f, err
	}
	out := Flow{AllowSelf: f.AllowSelf, Steps: []Step{}}
	for i, st := range f.Steps {
		c := Step{Name: strings.Join(strings.Fields(st.Name), " "), Mode: st.Mode, Approvers: slices.Compact(slices.Sorted(slices.Values(st.Approvers)))}
		switch {
		case utf8.RuneCountInString(c.Name) > MaxStepNameRunes:
			return f, invalid("tên bước {0} dài quá {1} ký tự", i+1, MaxStepNameRunes)
		case c.Mode != ModeAny && c.Mode != ModeAll:
			return f, invalid("bước {0}: chọn một người duyệt là đủ hoặc tất cả phải duyệt", i+1)
		case len(c.Approvers) == 0:
			return f, invalid("bước {0} chưa có người duyệt", i+1)
		case len(c.Approvers) > MaxApprovers:
			return f, invalid("bước {0} có tối đa {1} người duyệt", i+1, MaxApprovers)
		case slices.ContainsFunc(c.Approvers, func(id int64) bool { return !among(list, id) }):
			return f, invalid("bước {0}: người duyệt phải là thành viên xem được biểu mẫu", i+1)
		}
		out.Steps = append(out.Steps, c)
	}
	return out, nil
}

// SetFlow replaces a form's approval steps; owner only. Requests already running keep the steps they started with.
func (s *Service) SetFlow(ctx context.Context, u auth.User, formID string, f Flow) error {
	if _, err := s.owned(ctx, u, formID); err != nil {
		return err
	}
	f, err := s.cleanFlow(ctx, formID, f)
	if err != nil {
		return err
	}
	defer s.lock(formID)()
	if err := pages.CheckUnlocked(ctx, s.db, formID); err != nil {
		return err
	}
	cur, _, err := s.sync(ctx, formID)
	if err != nil {
		return err
	}
	if cur.Sys.Quiz == 1 && len(f.Steps) > 0 {
		return invalid(stepsWithQuiz)
	}
	if cur.Settings.Public == 1 && len(f.Steps) > 0 {
		return invalid("biểu mẫu đang nhận câu trả lời qua liên kết công khai, hãy tắt mục đó trước khi thêm bước duyệt")
	}
	err = s.writeSys(ctx, formID, func(sys *Sys) { sys.Steps = len(f.Steps) }, keepOpen)
	var refused *live.RefusedError
	if errors.As(err, &refused) {
		return invalid("biểu mẫu đang nhận câu trả lời qua liên kết công khai, hãy tắt mục đó trước khi thêm bước duyệt")
	}
	if err != nil {
		return err
	}
	steps, err := json.Marshal(f.Steps)
	if err != nil {
		return err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := cmp.Or(pages.StillOwner(ctx, tx, formID, u.ID), pages.CheckUnlocked(ctx, tx, formID)); err != nil {
			return err
		}
		if len(f.Steps) == 0 {
			_, err := tx.ExecContext(ctx, `DELETE FROM form_flows WHERE form_id = ?`, formID)
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO form_flows(form_id, allow_self, steps) VALUES (?, ?, ?)
			ON CONFLICT(form_id) DO UPDATE SET allow_self = excluded.allow_self, steps = excluded.steps`, formID, f.AllowSelf, string(steps))
		return err
	})
	if err != nil {
		_, _, again := s.sync(ctx, formID)
		return errors.Join(err, again)
	}
	s.audit(ctx, u.ID, "approval_steps", formID, map[string]any{"steps": f.Steps, "allow_self": f.AllowSelf})
	_, _, err = s.sync(ctx, formID)
	return err
}
