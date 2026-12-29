package form

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const (
	guestName      = "Khách"
	defaultConfirm = "Cảm ơn bạn! Câu trả lời đã được ghi nhận."
	sheetSuffix    = " — Câu trả lời"
	closedForNow   = "Biểu mẫu đang tạm đóng nên chưa nhận câu trả lời. Hãy quay lại sau."
	membersOnly    = "Biểu mẫu này chỉ nhận câu trả lời của thành viên"
	ownScript      = "Trang biểu mẫu này có mã riêng nên không gửi được câu trả lời cần duyệt. Hãy báo cho chủ biểu mẫu."
	sheetTime      = "2006-01-02 15:04:05"
)

// Service links each form to its response sheet and writes responses there as the server.
type Service struct {
	db         *sql.DB
	pages      *pages.Service
	users      *auth.Store
	srv        *live.Server
	store      *live.Store
	sheetFiles func(title string) []pages.File
	now        func() time.Time
	locks      sync.Map
	appOrigin  string
	onApproval func(ApprovalEvent)
	onResponse func(formID string, by int64, answers map[string]json.RawMessage)
	onStaleKey func(formID string, editors []auth.User)
	onAudit    func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)
}

func (s *Service) lock(formID string) func() {
	m, _ := s.locks.LoadOrStore(formID, new(sync.Mutex))
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func NewService(d *sql.DB, ps *pages.Service, users *auth.Store, srv *live.Server, store *live.Store, sheetFiles func(title string) []pages.File, now func() time.Time) *Service {
	return &Service{db: d, pages: ps, users: users, srv: srv, store: store, sheetFiles: sheetFiles, now: now}
}

// PageChanged syncs a form after a new version, which is how every form page comes to exist.
func (s *Service) PageChanged(ctx context.Context, pageID string) {
	var kind string
	if err := s.db.QueryRowContext(ctx, `SELECT live_kind FROM pages WHERE id = ?`, pageID).Scan(&kind); err != nil || kind != Kind.Name {
		return
	}
	if err := s.Sync(ctx, pageID); err != nil {
		log.Printf("form %s: %v", pageID, err)
	}
}

// Committed brings the response header up to date after a member changed the questions.
func (s *Service) Committed(ctx context.Context, pageID string, a live.Author, res live.Result) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("form %s: panic: %v", pageID, p)
		}
	}()
	for _, r := range res.Applied {
		if r.Coll == "fields" && !a.System() {
			if err := errors.Join(s.Sync(ctx, pageID), s.tellStale(ctx, pageID)); err != nil {
				log.Printf("form %s: %v", pageID, err)
			}
			return
		}
	}
}

// Sync makes sure the form has its response sheet and that the sheet's header matches the questions.
func (s *Service) Sync(ctx context.Context, formID string) error {
	defer s.lock(formID)()
	_, _, err := s.sync(ctx, formID)
	return err
}

func (s *Service) sync(ctx context.Context, formID string) (*Form, string, error) {
	owner, version, err := s.pages.OwnerVersion(ctx, formID)
	if err != nil {
		return nil, "", err
	}
	if err := s.srv.SeedIfEmpty(ctx, Kind, formID, version); err != nil {
		return nil, "", err
	}
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return nil, "", err
	}
	f := Load(recs)
	fl, err := s.flow(ctx, formID)
	if err != nil {
		return nil, "", err
	}
	q, err := loadQuiz(ctx, s.db, formID)
	if err != nil {
		return nil, "", err
	}
	shown := f.Sys
	f.Sys.Steps = len(fl.Steps)
	f.Sys.Quiz, f.Sys.Tries = q.marks()
	sheetID, err := s.ensureSheet(ctx, formID, owner, f)
	if err != nil {
		return nil, "", err
	}
	if f.Sys.Sheet != sheetID {
		f.Sys.Layout = Layout{}
	}
	lay, err := s.appendRow(ctx, sheetID, f, nil)
	if errors.Is(err, pages.ErrLocked) {
		log.Printf("form %s: the header waits for its locked answer sheet", formID)
		lay, err = f.Sys.Layout, nil
	}
	if err != nil {
		return nil, "", err
	}
	if f.Sys.Sheet != sheetID || f.Sys.Steps != shown.Steps || f.Sys.Quiz != shown.Quiz || f.Sys.Tries != shown.Tries || !sameLayout(f.Sys.Layout, lay) {
		f.Sys.Sheet, f.Sys.Layout = sheetID, lay
		if err := s.writeSys(ctx, formID, func(sys *Sys) {
			sys.Sheet, sys.Steps, sys.Layout = sheetID, len(fl.Steps), lay
			sys.Quiz, sys.Tries = q.marks()
		}, keepOpen); err != nil {
			return nil, "", err
		}
	}
	return f, sheetID, nil
}

func (s *Service) ensureSheet(ctx context.Context, formID string, owner int64, f *Form) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT sheet_id FROM form_sheets WHERE form_id = ?`, formID).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	u, err := s.users.UserByID(ctx, owner)
	if err != nil {
		return "", err
	}
	title := f.Settings.Title
	if title == "" {
		p, err := s.pages.Get(ctx, u, formID)
		if err != nil {
			return "", err
		}
		title = p.Title
	}
	if n := 200 - utf8.RuneCountInString(sheetSuffix); utf8.RuneCountInString(title) > n {
		title = string([]rune(title)[:n])
	}
	title += sheetSuffix
	p, err := s.pages.Create(ctx, u, title, s.sheetFiles(title))
	if err != nil {
		return "", err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO form_sheets(form_id, sheet_id)
		SELECT f.id, a.id FROM pages f JOIN pages a ON a.owner_id = f.owner_id WHERE f.id = ? AND a.id = ?`, formID, p.ID)
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return "", errors.Join(errFormOwnerChanged, err)
	}
	return p.ID, nil
}

var errFormOwnerChanged = errors.New("the form changed owner while its answer sheet was being made")

func newIDs() (func() string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	prefix, n := "f"+hex.EncodeToString(b)+":", 0
	return func() string { n++; return prefix + strconv.Itoa(n) }, nil
}

func sameLayout(a, b Layout) bool {
	return a.Tab == b.Tab && a.Head == b.Head && maps.Equal(a.Cols, b.Cols) && maps.Equal(a.Labels, b.Labels)
}

// appendRow writes the header and, unless row is nil, one response; it returns the layout to keep.
func (s *Service) appendRow(ctx context.Context, sheetID string, f *Form, row map[string]any) (Layout, error) {
	ids, err := newIDs()
	if err != nil {
		return Layout{}, err
	}
	lay := f.Sys.Layout
	_, err = s.srv.EditAsSystem(ctx, sheetID, sheet.Kind.Name, sheet.MaxWriteOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
		ops, l, err := Append(recs, f.Sys.Layout, f.Heads(), row, ids)
		lay = l
		return ops, err
	})
	return lay, err
}

type stop int

const (
	keepOpen stop = iota
	closeForm
	stopPublic
)

func (s *Service) writeSys(ctx context.Context, formID string, change func(*Sys), how stop) error {
	write := s.srv.EditAsSystem
	if how == keepOpen {
		write = s.srv.Maintain
	}
	_, err := write(ctx, formID, Kind.Name, 2, func(_ int64, recs []live.Record) ([]live.Op, error) {
		f := Load(recs)
		change(&f.Sys)
		data, err := json.Marshal(f.Sys)
		if err != nil {
			return nil, err
		}
		ops := []live.Op{{Op: "set", Coll: "sys", ID: "form", Data: data}}
		if how != keepOpen {
			if how == closeForm {
				f.Settings.Closed = 1
			} else {
				f.Settings.Public = 0
			}
			set, err := json.Marshal(f.Settings)
			if err != nil {
				return nil, err
			}
			ops = append(ops, live.Op{Op: "set", Coll: "settings", ID: "form", Data: set})
		}
		return ops, nil
	})
	return err
}

func msg(text string) map[string]any { return map[string]any{"error": text} }

// OnResponse registers fn to run after each stored response with the answers as accepted; call it before serving.
func (s *Service) OnResponse(fn func(formID string, by int64, answers map[string]json.RawMessage)) {
	s.onResponse = fn
}

// admit returns the name to store for who answers, or why the form takes no answer from them.
func (s *Service) admit(ctx context.Context, f *Form, fl Flow, by live.Submitter) (who, refusal string, err error) {
	switch {
	case f.Settings.Closed == 1:
		return "", "Biểu mẫu đã đóng, không nhận thêm câu trả lời", nil
	case by.Public && (f.Settings.Public != 1 || len(fl.Steps) > 0):
		return "", membersOnly, nil
	case len(fl.Steps) > 0 && !by.Shell:
		return "", ownScript, nil
	case by.Public:
		return guestName, "", nil
	}
	u, err := s.users.UserByID(ctx, by.UserID)
	if err != nil {
		return "", "", err
	}
	if u.External && len(fl.Steps) > 0 {
		return "", membersOnly, nil
	}
	return cmp.Or(u.Name, u.Email), "", nil
}

// Submit validates one response and appends it to the form's sheet. On a form with approval steps it first stores a
// request, and on one that marks its answers a result, so a sheet that cannot be written for a moment does not lose it.
// A response sent again under its id gets 200 and the first reply, or 409 when the answers differ.
func (s *Service) Submit(ctx context.Context, formID string, by live.Submitter, answers map[string]json.RawMessage) (int, any) {
	defer s.lock(formID)()
	if reply, err := s.sentBefore(ctx, formID, by, answers); errors.Is(err, errSentOther) {
		return http.StatusConflict, msg(sentOther)
	} else if err != nil {
		return s.broke(formID, err)
	} else if reply != nil {
		return http.StatusOK, reply
	}
	if err := s.takesAnswers(ctx, formID); err != nil {
		return s.broke(formID, err)
	}
	ctx = live.WithUnlocked(ctx, formID)
	f, sheetID, err := s.sync(ctx, formID)
	if err != nil {
		return s.broke(formID, err)
	}
	fl, err := s.flow(ctx, formID)
	if err != nil {
		return s.broke(formID, err)
	}
	who, refusal, err := s.admit(ctx, f, fl, by)
	var quiz Quiz
	if err == nil && refusal == "" {
		if quiz, err = loadQuiz(ctx, s.db, formID); err == nil {
			refusal, err = s.quizRefusal(ctx, s.db, formID, quiz, by)
		}
	}
	switch {
	case err != nil:
		return s.broke(formID, err)
	case refusal != "":
		return http.StatusForbidden, msg(refusal)
	case f.Sys.Count >= MaxResponses:
		return s.full(ctx, formID, by, fmt.Sprintf("Biểu mẫu đã nhận đủ %d câu trả lời", MaxResponses))
	}
	asked := Shown(f.Fields, answers, f.takesFiles(by))
	cells, err := Answers(asked, answers)
	var files map[string][]pages.FormFile
	if err == nil {
		files, err = s.claim(ctx, formID, by, asked, cells)
	}
	var bad *AnswerError
	if errors.As(err, &bad) {
		fields := bad.Fields
		if fields == nil {
			fields = map[string]string{}
		}
		return http.StatusBadRequest, map[string]any{"error": bad.Error(), "fields": fields}
	}
	if err != nil {
		return s.broke(formID, err)
	}
	if len(files) > 0 {
		ctx = context.WithoutCancel(ctx)
	}
	sum, err := answersSum(answers)
	if err != nil {
		return s.broke(formID, err)
	}
	store := func(sent []Answer) (stored, error) { return stored{}, nil }
	switch {
	case len(fl.Steps) > 0:
		store = func(sent []Answer) (stored, error) {
			id, err := s.startRequest(ctx, formID, by, sum, sent, fl)
			return stored{"form_requests", id}, err
		}
	case quiz.On:
		store = func(sent []Answer) (stored, error) {
			id, err := s.startResult(ctx, formID, by, asked, answers, sent)
			return stored{"form_quiz_results", id}, err
		}
	}
	status, reply := s.keep(ctx, formID, sheetID, by, sum, who, f, store, snapshotAnswers(asked, cells, files))
	if status != http.StatusCreated {
		if err := s.pages.ReleaseFormFiles(ctx, files); err != nil {
			log.Printf("form submit %s: %v", formID, err)
		}
		return status, reply
	}
	if text := leftOut(f.Fields, asked, answers); text != "" {
		reply.(map[string]any)["note"] = text
	}
	if s.onResponse != nil {
		s.onResponse(formID, by.UserID, told(asked, answers, files))
	}
	return status, reply
}

type stored struct {
	table string
	id    int64
}

func (s *Service) keep(ctx context.Context, formID, sheetID string, by live.Submitter, sum, who string, f *Form, store func([]Answer) (stored, error), answers []Answer) (int, any) {
	own, err := store(answers)
	switch {
	case errors.Is(err, errOutOfTries):
		return http.StatusForbidden, msg(outOfTries)
	case errors.Is(err, errFormMoved):
		return http.StatusConflict, msg(formMoved)
	case err != nil:
		return s.broke(formID, err)
	}
	request, result := int64(0), int64(0)
	var lay Layout
	switch {
	case own.table == "form_requests":
		request, ctx = own.id, context.WithoutCancel(ctx)
		lay, err = s.mirrorOne(ctx, sheetID, f, request)
	case own.id != 0:
		result, ctx = own.id, context.WithoutCancel(ctx)
		lay, err = s.mirrorResult(ctx, sheetID, f, result)
	default:
		cells := s.answerCells(answers)
		cells[TimeKey] = "'" + s.now().In(zone).Format(sheetTime)
		cells[WhoKey] = "'" + who
		ctx = context.WithoutCancel(ctx)
		if lay, err = s.appendRow(ctx, sheetID, f, cells); err == nil {
			if err := s.remember(ctx, s.db, formID, by, sum, 0); err != nil {
				log.Printf("form submit %s: %v", formID, err)
			}
		}
	}
	var refused *live.RefusedError
	full := errors.Is(err, live.ErrLimit) || errors.Is(err, sheet.ErrTooMany)
	if own.id != 0 && (full || errors.As(err, &refused) || result != 0 && errors.Is(err, pages.ErrLocked)) {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM `+own.table+` WHERE id = ?`, own.id); err != nil {
			log.Printf("form submit %s: %v", formID, err)
			return http.StatusInternalServerError, msg("lỗi máy chủ")
		}
	}
	switch {
	case errors.Is(err, pages.ErrLocked):
		return s.broke(formID, err)
	case full:
		return s.full(ctx, formID, by, "Bảng câu trả lời đã đầy")
	case errors.As(err, &refused):
		return http.StatusBadRequest, msg("Không ghi được câu trả lời: " + refused.Reason)
	}
	if err != nil {
		log.Printf("form submit %s: %v", formID, err)
		if own.id == 0 {
			return http.StatusInternalServerError, msg("lỗi máy chủ")
		}
	}
	count := f.Sys.Count + 1
	how := keepOpen
	if count >= MaxResponses {
		how = stopFor(by)
	}
	if err := s.writeSys(ctx, formID, func(sys *Sys) { sys.Count, sys.Layout = count, lay }, how); err != nil {
		log.Printf("form count %s: %v", formID, err)
	}
	reply := map[string]any{"ok": true, "confirm": cmp.Or(f.Settings.Confirm, defaultConfirm)}
	if request != 0 {
		reply["approval"] = request
		if list, err := s.list(ctx, `r.id = ?`, request); err != nil || len(list) == 0 {
			log.Printf("form request %d: %v", request, err)
		} else {
			s.ask(ctx, list[0])
		}
	}
	if result != 0 {
		q, err := loadQuiz(ctx, s.db, formID)
		if err == nil {
			reply["quiz"], err = s.ownResult(ctx, by.UserID, formID, q, result)
		}
		if err != nil {
			log.Printf("form result %d: %v", result, err)
		}
	}
	return http.StatusCreated, reply
}

func (s *Service) takesAnswers(ctx context.Context, formID string) error {
	form, sheet, err := pages.FormLocks(ctx, s.db, formID)
	if err == nil && (form || sheet) {
		return pages.ErrLocked
	}
	return err
}

// SheetForm returns the form whose answers go to sheetID, or "" when there is none.
func (s *Service) SheetForm(ctx context.Context, sheetID string) (string, error) {
	formID, _, err := s.linkedSheet(ctx, sheetID)
	if errors.Is(err, pages.ErrNotFound) || formID == sheetID {
		return "", nil
	}
	return formID, err
}

// Unlocked brings a form's answer sheet up to date with what it could not take while one of them was locked.
func (s *Service) Unlocked(ctx context.Context, pageID string) {
	formID, _, err := s.linkedSheet(ctx, pageID)
	if errors.Is(err, pages.ErrNotFound) {
		return
	}
	if err == nil {
		for _, table := range mirrored {
			_, now := s.db.ExecContext(ctx, `UPDATE `+table+` SET mirror_at = ? WHERE form_id = ? AND mirror_at IS NOT NULL`, s.now().Unix(), formID)
			err = errors.Join(err, now)
		}
	}
	if err != nil {
		log.Printf("form of %s: %v", pageID, err)
		return
	}
	s.mirror(ctx, formID)
}

// stopFor closes a form a member filled up; a public visitor only turns public answers off, so strangers cannot close it for good.
func stopFor(by live.Submitter) stop {
	if by.Public {
		return stopPublic
	}
	return closeForm
}

func (s *Service) full(ctx context.Context, formID string, by live.Submitter, text string) (int, any) {
	if err := s.writeSys(ctx, formID, func(*Sys) {}, stopFor(by)); err != nil {
		log.Printf("form close %s: %v", formID, err)
	}
	return http.StatusForbidden, msg(text)
}

var zone = func() *time.Location {
	loc, err := time.LoadLocation(sheet.DefaultTZ)
	if err != nil {
		return time.UTC
	}
	return loc
}()
