package form

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const (
	// MaxFiles is how many files one answer holds.
	MaxFiles = 5

	filesListed  = 500
	leftOutNamed = 3
	fileGone     = "Tệp không còn hoặc đã được gửi, hãy chọn lại"
	noFiles      = "Biểu mẫu này không nhận tệp từ khách"
	noQuestion   = "Câu hỏi này không còn nhận tệp, hãy tải lại trang"
	noRoom       = "Biểu mẫu chưa nhận thêm tệp được, hãy báo cho chủ biểu mẫu"
)

var fileIDs = regexp.MustCompile(`[0-9a-f]{32}`)

// AnswerFile is a file of an answer; a member who may read the response opens it at /form-files/{id}.
type AnswerFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// SentFile is a file of any response of a form, with the question it answers.
type SentFile struct {
	pages.FormFile
	Label, Sender string
}

// LinkFiles sets the address the answer sheet uses for links to files; call it before serving.
func (s *Service) LinkFiles(appOrigin string) { s.appOrigin = strings.TrimRight(appOrigin, "/") }

func sender(by live.Submitter) pages.FormSender {
	return pages.FormSender{UserID: by.UserID, Visit: by.Visit}
}

func (f *Form) takesFiles(by live.Submitter) bool { return !by.Public || f.Settings.Files == 1 }

// AcceptsFile returns 0 when by may send a file for the question field now, else the refusal; the limits on who may answer are
// the same as on Submit.
func (s *Service) AcceptsFile(ctx context.Context, formID string, by live.Submitter, field string) (int, any) {
	_, code, refusal := s.fileQuestion(ctx, formID, by, field)
	return code, refusal
}

func (s *Service) fileQuestion(ctx context.Context, formID string, by live.Submitter, field string) (Field, int, any) {
	broke := func(err error) (Field, int, any) {
		code, out := s.broke(formID, err)
		return Field{}, code, out
	}
	if err := s.takesAnswers(ctx, formID); err != nil {
		return broke(err)
	}
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return broke(err)
	}
	f := Load(recs)
	fl, err := s.flow(ctx, formID)
	if err != nil {
		return broke(err)
	}
	_, reason, err := s.admit(ctx, f, fl, by)
	if err == nil && reason == "" {
		var q Quiz
		if q, err = loadQuiz(ctx, s.db, formID); err == nil {
			reason, err = s.quizRefusal(ctx, s.db, formID, q, by)
		}
	}
	if err != nil {
		return broke(err)
	}
	if reason == "" && !f.takesFiles(by) {
		reason = noFiles
	}
	if reason != "" {
		return Field{}, http.StatusForbidden, msg(reason)
	}
	i := slices.IndexFunc(f.Fields, func(q Field) bool { return q.ID == field && q.Type == "file" })
	if i < 0 {
		return Field{}, http.StatusNotFound, msg(noQuestion)
	}
	return f.Fields[i], 0, nil
}

// Upload stores a file for the response by is filling in, after the checks of AcceptsFile.
func (s *Service) Upload(ctx context.Context, formID string, by live.Submitter, up live.FormUpload) (int, any) {
	q, code, refusal := s.fileQuestion(ctx, formID, by, up.Field)
	if code != 0 {
		return code, refusal
	}
	file, err := s.pages.AddFormFile(ctx, formID, up.Field, sender(by), q.Kinds, up.Name, up.Body)
	switch {
	case err == nil:
		return http.StatusCreated, map[string]any{"id": file.ID, "name": file.Name, "size": file.Size}
	case errors.Is(err, pages.ErrQuota):
		return http.StatusForbidden, msg(noRoom)
	case errors.Is(err, pages.ErrFormFileLimit):
		return http.StatusTooManyRequests, msg(err.Error())
	case errors.Is(err, pages.ErrFormFileTooLarge):
		return http.StatusRequestEntityTooLarge, msg(plain(err))
	case errors.Is(err, pages.ErrInvalid):
		return http.StatusBadRequest, msg(plain(err))
	case errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, io.ErrUnexpectedEOF):
		return http.StatusBadRequest, msg(live.FormFileUnreadable)
	}
	return s.broke(formID, err)
}

func plain(err error) string { return strings.TrimPrefix(err.Error(), pages.ErrInvalid.Error()+": ") }

// DropFile removes a file by uploaded and has not sent yet.
func (s *Service) DropFile(ctx context.Context, formID string, by live.Submitter, id string) (int, any) {
	if err := s.pages.DropFormFile(ctx, formID, id, sender(by)); err != nil {
		return s.broke(formID, err)
	}
	return http.StatusOK, map[string]any{"ok": true}
}

func (s *Service) broke(formID string, err error) (int, any) {
	if errors.Is(err, pages.ErrLocked) {
		return http.StatusForbidden, msg(closedForNow)
	}
	log.Printf("form %s: %v", formID, err)
	return http.StatusInternalServerError, msg("lỗi máy chủ")
}

// claim ties the uploads named in cells to this response and puts the files in place of their ids.
func (s *Service) claim(ctx context.Context, formID string, by live.Submitter, fields []Field, cells map[string]any) (map[string][]pages.FormFile, error) {
	ids, kinds := map[string][]string{}, map[string][]string{}
	for _, f := range fields {
		if list, ok := cells[f.ID].([]string); ok {
			ids[f.ID], kinds[f.ID] = list, f.Kinds
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	files, bad, err := s.pages.ClaimFormFiles(ctx, formID, sender(by), ids, kinds)
	if err != nil {
		return nil, err
	}
	if len(bad) > 0 {
		out := map[string]string{}
		for _, id := range bad {
			out[id] = fileGone
		}
		return nil, &AnswerError{Fields: out}
	}
	return files, nil
}

func answerFiles(files []pages.FormFile) []AnswerFile {
	var out []AnswerFile
	for _, f := range files {
		out = append(out, AnswerFile{ID: f.ID, Name: f.Name, Size: f.Size})
	}
	return out
}

func fileNames(files []AnswerFile) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Name)
	}
	return out
}

// fileCell is how the answer sheet shows files: a line with the name and the address of each.
func (s *Service) fileCell(files []AnswerFile) string {
	var lines []string
	for _, f := range files {
		lines = append(lines, fmt.Sprintf("%s — %s/form-files/%s", f.Name, s.appOrigin, f.ID))
	}
	return "'" + strings.Join(lines, "\n")
}

// leftOut names the questions that were answered but not asked, for the sender; it is empty when there are none.
func leftOut(fields, asked []Field, raw map[string]json.RawMessage) string {
	var labels []string
	for _, f := range fields {
		if f.Type != "heading" && !blank(raw[f.ID]) && !slices.ContainsFunc(asked, func(a Field) bool { return a.ID == f.ID }) {
			labels = append(labels, "“"+f.Label+"”")
		}
	}
	if len(labels) == 0 {
		return ""
	}
	if len(labels) > leftOutNamed {
		labels = append(labels[:leftOutNamed], "…")
	}
	return "Không ghi câu trả lời của câu đang ẩn: " + strings.Join(labels, ", ")
}

// told is the response as automations get it: questions that were not asked are left out and files are only named.
func told(fields []Field, raw map[string]json.RawMessage, files map[string][]pages.FormFile) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, f := range fields {
		if f.Type == "file" {
			if names, err := json.Marshal(fileNames(answerFiles(files[f.ID]))); err == nil && len(files[f.ID]) > 0 {
				out[f.ID] = names
			}
		} else if v, ok := raw[f.ID]; ok && f.Type != "heading" {
			out[f.ID] = v
		}
	}
	return out
}

func (s *Service) linkedSheet(ctx context.Context, pageID string) (formID, sheetID string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT form_id, sheet_id FROM form_sheets WHERE form_id = ?1 OR sheet_id = ?1`, pageID).Scan(&formID, &sheetID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", pages.ErrNotFound
	}
	return formID, sheetID, err
}

// inSheet returns the ids of the files that the answer sheet shows userID now, only id when it is not empty. Deleting a row takes its files out,
// undo or a restore puts them back.
func (s *Service) inSheet(ctx context.Context, userID int64, sheetID, id string) (map[string]bool, error) {
	if _, err := s.pages.Access(ctx, userID, sheetID); err != nil {
		return nil, err
	}
	recs, err := s.store.SnapshotWith(ctx, sheetID, "rows", id)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, text := range sheet.Load(recs).Texts() {
		for _, id := range fileIDs.FindAllString(text, -1) {
			out[id] = true
		}
	}
	return out, nil
}

// File returns a sent file for someone who may read its response now: a reader of the answer sheet while a row there
// still shows the file, or whoever Request lets see the approval request.
func (s *Service) File(ctx context.Context, userID int64, id string) (pages.FormFile, error) {
	f, err := s.pages.SentFormFile(ctx, id)
	if err != nil {
		return pages.FormFile{}, err
	}
	u, err := s.users.UserByID(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return pages.FormFile{}, pages.ErrNotFound
	}
	if err != nil {
		return pages.FormFile{}, err
	}
	member, guest, err := s.users.Admit(ctx, u.Email)
	if err != nil || !member && !guest {
		return pages.FormFile{}, cmp.Or(err, pages.ErrNotFound)
	}
	_, sheetID, err := s.linkedSheet(ctx, f.FormID)
	if err == nil {
		var shown map[string]bool
		if shown, err = s.inSheet(ctx, userID, sheetID, id); err == nil && !shown[id] {
			err = pages.ErrNotFound
		}
	}
	if errors.Is(err, pages.ErrNotFound) && f.Request != 0 {
		_, err = s.Request(ctx, u, f.Request)
	}
	if err != nil {
		return pages.FormFile{}, err
	}
	return f, nil
}

// OpenFormFile opens a file File allows.
func (s *Service) OpenFormFile(ctx context.Context, userID int64, id string) (pages.FormFile, *os.File, error) {
	f, err := s.File(ctx, userID, id)
	if err != nil {
		return pages.FormFile{}, nil, err
	}
	file, err := s.pages.OpenFormFile(f)
	return f, file, err
}

// Files lists the newest files the answer sheet of a form shows, for its readers; pageID is the form or the sheet.
func (s *Service) Files(ctx context.Context, u auth.User, pageID string) ([]SentFile, error) {
	formID, sheetID, err := s.linkedSheet(ctx, pageID)
	if err != nil {
		return nil, err
	}
	if _, err := s.pages.Access(ctx, u.ID, sheetID); err != nil {
		return nil, err
	}
	list, err := s.pages.SentFormFiles(ctx, formID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	shown, err := s.inSheet(ctx, u.ID, sheetID, "")
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(f pages.FormFile) bool { return !shown[f.ID] })
	list = list[:min(len(list), filesListed)]
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return nil, err
	}
	labels, names := map[string]string{}, map[int64]string{0: guestName}
	for _, q := range Load(recs).Fields {
		labels[q.ID] = q.Label
	}
	out := make([]SentFile, len(list))
	for i, f := range list {
		out[i] = SentFile{FormFile: f, Label: labels[f.FieldID]}
		if out[i].Sender, err = s.name(ctx, names, f.Uploader); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ReadsAnswers reports whether pageID is a form or answer sheet that files were sent to and whose answers u may read.
func (s *Service) ReadsAnswers(ctx context.Context, u auth.User, pageID string) (bool, error) {
	formID, sheetID, err := s.linkedSheet(ctx, pageID)
	if err == nil {
		_, err = s.pages.Access(ctx, u.ID, sheetID)
	}
	if errors.Is(err, pages.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.pages.HasSentFormFiles(ctx, formID)
}

// SweepFiles removes files that were never sent within a day, and sent ones that two checks a day apart found in no row of
// the answer sheet, snapshot of it or approval request. Files of a form without an answer sheet stay.
func (s *Service) SweepFiles(ctx context.Context) error {
	errs := []error{s.pages.DropUnsentFormFiles(ctx)}
	forms, err := s.pages.FormsToSweep(ctx)
	errs = append(errs, err)
	for _, id := range forms {
		if err := s.sweepForm(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("form %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) sweepForm(ctx context.Context, formID string) error {
	defer s.lock(formID)()
	return s.pages.SweepFormFiles(ctx, formID, func(ids []string) (map[string]bool, error) { return s.filesInUse(ctx, formID, ids) })
}

func (s *Service) filesInUse(ctx context.Context, formID string, ids []string) (map[string]bool, error) {
	left := map[string]bool{}
	for _, id := range ids {
		left[id] = true
	}
	used := map[string]bool{}
	find := func(data []byte) bool {
		for _, m := range fileIDs.FindAll(data, -1) {
			if id := string(m); left[id] {
				used[id] = true
				delete(left, id)
			}
		}
		return len(left) == 0
	}
	for _, id := range ids {
		f, err := s.pages.SentFormFile(ctx, id)
		if err != nil && !errors.Is(err, pages.ErrNotFound) {
			return nil, err
		}
		if f.Request == 0 {
			continue
		}
		var answers []byte
		if err := s.db.QueryRowContext(ctx, `SELECT answers FROM form_requests WHERE id = ?`, f.Request).Scan(&answers); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		find(answers)
	}
	waiting, err := s.texts(ctx, `SELECT sent FROM form_quiz_results WHERE form_id = ? AND sent <> ''`, formID)
	if err != nil {
		return nil, err
	}
	for _, sent := range waiting {
		find([]byte(sent))
	}
	_, sheetID, err := s.linkedSheet(ctx, formID)
	if errors.Is(err, pages.ErrNotFound) {
		maps.Copy(used, left)
		return used, nil
	}
	if len(left) == 0 {
		return used, err
	}
	if err != nil {
		return nil, err
	}
	return used, s.store.EachStored(ctx, sheetID, find)
}
