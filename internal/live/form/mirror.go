package form

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"slices"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const (
	catchUpEvery = time.Minute
	mirrorRetry  = 5 * time.Minute
	mirrorBatch  = 50
	stuckEvery   = 10
	resultBatch  = 500
)

var mirrored = []string{"form_requests", "form_quiz_results"}

// stateText is the approval state as the answer sheet shows it.
func stateText(r Request) string {
	where := fmt.Sprintf("bước %d/%d", r.Step, r.StepCount)
	if r.StepName != "" {
		where += ": " + r.StepName
	}
	switch r.Status {
	case StatusApproved:
		return "Đã duyệt"
	case StatusRefused:
		return "Bị từ chối (" + where + ")"
	case StatusWithdrawn:
		return "Đã rút"
	}
	return "Chờ duyệt (" + where + ")"
}

func (s *Service) sheetCells(r Request, answers []Answer) map[string]any {
	cells := s.answerCells(answers)
	cells[TimeKey], cells[WhoKey], cells[StateKey] = "'"+r.CreatedAt.In(zone).Format(sheetTime), "'"+r.Submitter, "'"+stateText(r)
	return cells
}

func (s *Service) answerCells(answers []Answer) map[string]any {
	cells := map[string]any{}
	for _, a := range answers {
		if a.Value != nil {
			cells[a.ID] = s.cell(a)
		}
	}
	return cells
}

func (s *Service) mirror(ctx context.Context, formID string) {
	defer s.lock(formID)()
	_, locked, err := pages.FormLocks(ctx, s.db, formID)
	if locked {
		return
	}
	var f *Form
	var sheetID string
	if err == nil {
		f, sheetID, err = s.sync(ctx, formID)
	}
	if err == nil {
		err = s.mirrorDue(ctx, formID, sheetID, f)
	}
	if err == nil {
		err = s.mirrorResults(ctx, formID, sheetID, f)
	}
	if err != nil {
		log.Printf("form %s: answer sheet: %v", formID, err)
		for _, table := range mirrored {
			s.mirrorLater(ctx, table, `form_id = ? AND mirror_at IS NOT NULL`, formID)
		}
	}
}

func (s *Service) mirrorLater(ctx context.Context, table, where string, arg any) {
	if _, err := s.db.ExecContext(ctx, `UPDATE `+table+` SET mirror_at = ? WHERE `+where, s.now().Add(mirrorRetry).Unix(), arg); err != nil {
		log.Printf("%s %v: %v", table, arg, err)
	}
}

func (s *Service) mirrorDue(ctx context.Context, formID, sheetID string, f *Form) error {
	due, err := s.list(ctx, `r.form_id = ? AND r.mirror_at <= ? ORDER BY r.mirror_at, r.id LIMIT ?`, formID, s.now().Unix(), mirrorBatch)
	if err != nil {
		return err
	}
	for _, r := range due {
		lay, err := s.mirrorOne(ctx, sheetID, f, r.ID)
		if err != nil {
			log.Printf("form %s: answer sheet: request %d: %v", formID, r.ID, err)
			s.mirrorLater(ctx, "form_requests", `id = ?`, r.ID)
			continue
		}
		if err := s.keepLayout(ctx, formID, f, lay); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) keepLayout(ctx context.Context, formID string, f *Form, lay Layout) error {
	if sameLayout(f.Sys.Layout, lay) {
		return nil
	}
	f.Sys.Layout = lay
	return s.writeSys(ctx, formID, func(sys *Sys) { sys.Layout = lay }, keepOpen)
}

// mirrorOne writes a request's row, or only its state when the row is already there; a row someone deleted stays deleted.
func (s *Service) mirrorOne(ctx context.Context, sheetID string, f *Form, id int64) (Layout, error) {
	lay := f.Sys.Layout
	var rev int64
	var row, raw string
	if err := s.db.QueryRowContext(ctx, `SELECT rev, sheet_row, answers FROM form_requests WHERE id = ?`, id).Scan(&rev, &row, &raw); err != nil {
		return lay, err
	}
	list, err := s.list(ctx, `r.id = ?`, id)
	if err != nil || len(list) == 0 {
		return lay, cmp.Or(err, sql.ErrNoRows)
	}
	if row == "" {
		var answers []Answer
		if err := json.Unmarshal([]byte(raw), &answers); err != nil {
			return lay, err
		}
		if lay, err = s.appendRow(ctx, sheetID, f, s.sheetCells(list[0], answers)); err != nil {
			return f.Sys.Layout, err
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE form_requests SET sheet_row = ? WHERE id = ?`, lay.row, id); err != nil {
			return lay, err
		}
	} else if err := s.writeState(ctx, sheetID, lay, sheetRow{row, map[string]any{StateKey: "'" + stateText(list[0])}}); err != nil {
		return lay, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE form_requests SET mirror_at = NULL WHERE id = ? AND rev = ?`, id, rev)
	return lay, err
}

type sheetRow struct {
	id    string
	cells map[string]any
}

func (s *Service) writeState(ctx context.Context, sheetID string, lay Layout, rows ...sheetRow) error {
	ids, err := newIDs()
	if err != nil {
		return err
	}
	_, err = s.srv.EditAsSystem(ctx, sheetID, sheet.Kind.Name, sheet.MaxWriteOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
		g := sheet.Load(recs)
		tab := ""
		for _, t := range g.Tabs() {
			if t.ID == lay.Tab {
				tab = t.Name
			}
		}
		var ops []sheet.A1Op
		for _, row := range rows {
			r := g.RowRank(lay.Tab, row.id)
			for _, k := range slices.Sorted(maps.Keys(row.cells)) {
				if c := g.ColRank(lay.Tab, lay.Cols[k]); r > 0 && c > 0 && tab != "" {
					ops = append(ops, sheet.A1Op{Tab: tab, Set: fmt.Sprintf("%s%d", colName(c), r), Inputs: [][]any{{row.cells[k]}}})
				}
			}
		}
		if len(ops) == 0 {
			return nil, nil
		}
		return sheet.Expand(g, ops, ids)
	})
	return err
}

var resultText = map[string]string{ResultPassed: "Đạt", ResultFailed: "Không đạt", ResultPending: "Chờ chấm"}

func resultCells(r quizResult) map[string]any {
	cells := map[string]any{ScoreKey: float64(r.Score), MaxKey: float64(r.Max), ResultKey: "'" + resultText[r.Status]}
	if r.Status == ResultPending {
		cells[ScoreKey] = nil
	}
	return cells
}

func (s *Service) mirrorResult(ctx context.Context, sheetID string, f *Form, id int64) (Layout, error) {
	var sent string
	if err := s.db.QueryRowContext(ctx, `SELECT sent FROM form_quiz_results WHERE id = ?`, id).Scan(&sent); err != nil {
		return f.Sys.Layout, err
	}
	r, err := scanResult(s.db.QueryRowContext(ctx, `SELECT `+resultCols+` FROM form_quiz_results WHERE id = ?`, id).Scan)
	if err != nil {
		return f.Sys.Layout, err
	}
	var answers []Answer
	if err := json.Unmarshal([]byte(sent), &answers); err != nil {
		return f.Sys.Layout, err
	}
	who, err := s.name(ctx, map[int64]string{0: guestName}, r.User)
	if err != nil {
		return f.Sys.Layout, err
	}
	cells := s.answerCells(answers)
	maps.Copy(cells, resultCells(r))
	maps.DeleteFunc(cells, func(_ string, v any) bool { return v == nil })
	cells[TimeKey], cells[WhoKey] = "'"+r.At.In(zone).Format(sheetTime), "'"+who
	lay, err := s.appendRow(ctx, sheetID, f, cells)
	if err != nil {
		return f.Sys.Layout, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE form_quiz_results SET sheet_row = ?, sent = '', mirror_at = NULL WHERE id = ?`, lay.row, id)
	return lay, err
}

func (s *Service) mirrorResults(ctx context.Context, formID, sheetID string, f *Form) error {
	for {
		var added []int64
		var rows []sheetRow
		var written []int64
		if err := eachResult(ctx, s.db, `form_id = ? AND mirror_at <= ? ORDER BY mirror_at, id LIMIT ?`, []any{formID, s.now().Unix(), resultBatch}, func(r quizResult) {
			if r.Row == "" {
				added = append(added, r.ID)
				return
			}
			rows, written = append(rows, sheetRow{r.Row, resultCells(r)}), append(written, r.ID)
		}); err != nil || len(added)+len(rows) == 0 {
			return err
		}
		for _, id := range added {
			lay, err := s.mirrorResult(ctx, sheetID, f, id)
			if err != nil {
				return err
			}
			if err := s.keepLayout(ctx, formID, f, lay); err != nil {
				return err
			}
		}
		if len(rows) == 0 {
			continue
		}
		if err := s.writeState(ctx, sheetID, f.Sys.Layout, rows...); err != nil {
			return err
		}
		if err := s.inTx(ctx, func(tx *sql.Tx) error {
			for _, id := range written {
				if _, err := tx.ExecContext(ctx, `UPDATE form_quiz_results SET mirror_at = NULL WHERE id = ?`, id); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
}

// CatchUp writes the sheet rows that failed earlier; with stuck it also looks for open steps that nobody can finish.
func (s *Service) CatchUp(ctx context.Context, stuck bool) error {
	forms, err := s.texts(ctx, `SELECT form_id FROM form_requests WHERE mirror_at <= ?1 UNION SELECT form_id FROM form_quiz_results WHERE mirror_at <= ?1`, s.now().Unix())
	if err != nil {
		return err
	}
	for _, id := range forms {
		s.mirror(ctx, id)
	}
	if !stuck {
		return nil
	}
	if forms, err = s.texts(ctx, `SELECT DISTINCT r.form_id FROM form_requests r JOIN pages p ON p.id = r.form_id
		WHERE r.status = ? AND r.told_step <> r.step AND p.deleted_at IS NULL`, StatusRunning); err != nil {
		return err
	}
	for _, id := range forms {
		if err := s.findStuck(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) findStuck(ctx context.Context, formID string) error {
	members, err := s.members(ctx, formID)
	if err != nil {
		return err
	}
	list, err := s.list(ctx, `r.form_id = ? AND r.status = 'running' AND r.told_step <> r.step ORDER BY r.id`, formID)
	if err != nil {
		return err
	}
	names := map[int64]string{}
	for _, r := range list {
		steps, err := s.steps(ctx, r, members, names)
		if err != nil {
			return err
		}
		if steps[r.Step-1].Stuck {
			s.tellStuck(ctx, r)
		}
	}
	return nil
}

func (s *Service) texts(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Run catches up at start and then every minute until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(catchUpEvery)
	defer t.Stop()
	for n := 0; ; n++ {
		if err := s.CatchUp(ctx, n%stuckEvery == 0); err != nil && ctx.Err() == nil {
			log.Printf("form approvals: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
