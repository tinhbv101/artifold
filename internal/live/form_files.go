package live

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const (
	filePerIPDay      = 20
	filePerIPDayTotal = 60
	filePerIPMinute   = 20
	filePerUserMinute = 60
	publicFilesAtOnce = 8
	memberFilesAtOnce = 16
	senderFilesAtOnce = 2
	formFileStart     = 10 * time.Second
	formFileSilence   = 30 * time.Second
	formFileTime      = 6 * time.Minute
	formFileOverhead  = 64 << 10
	maxVisitBytes     = 64
	maxFormFileDrop   = 1 << 10
	formFileShare     = "địa chỉ mạng này đã gửi đủ số tệp trong ngày, hãy thử lại vào ngày mai"
	// FormFileUnreadable is the message for a file that did not arrive whole.
	FormFileUnreadable = "không đọc được tệp gửi lên, hãy thử lại"
)

var formVisit = regexp.MustCompile(`^[A-Za-z0-9_-]{32,64}$`)

// FormUpload is one file on its way to a question; Body is read as it arrives.
type FormUpload struct {
	Field, Name string
	Body        io.Reader
}

// FormFileHandlers answer with a status and a JSON body. Accepts runs before any of the file is read and returns 0 to let it through.
type FormFileHandlers struct {
	Accepts func(ctx context.Context, pageID string, by Submitter, field string) (int, any)
	Upload  func(ctx context.Context, pageID string, by Submitter, up FormUpload) (int, any)
	Drop    func(ctx context.Context, pageID string, by Submitter, id string) (int, any)
}

type formFiles struct {
	FormFileHandlers
	once                                sync.Once
	perIP, perUser, perDay, perDayTotal *ratelimit.Limiter

	mu                     sync.Mutex
	bySender               map[string]int
	publicBusy, memberBusy int
}

// enter takes one of the places for running uploads, unless they or the sender's share of them are used up.
func (ff *formFiles) enter(sender string, public bool) (leave func(), ok bool) {
	busy, most := &ff.memberBusy, memberFilesAtOnce
	if public {
		busy, most = &ff.publicBusy, publicFilesAtOnce
	}
	ff.mu.Lock()
	defer ff.mu.Unlock()
	if *busy >= most || ff.bySender[sender] >= senderFilesAtOnce {
		return nil, false
	}
	*busy++
	ff.bySender[sender]++
	return func() {
		ff.mu.Lock()
		defer ff.mu.Unlock()
		*busy--
		if ff.bySender[sender]--; ff.bySender[sender] == 0 {
			delete(ff.bySender, sender)
		}
	}, true
}

// arriving moves the read deadline on with the bytes that come in, once file is set and never past end.
type arriving struct {
	io.ReadCloser
	deadline func(time.Time) error
	end      time.Time
	file     bool
}

func (a *arriving) Read(p []byte) (int, error) {
	n, err := a.ReadCloser.Read(p)
	if a.file && n > 0 {
		a.more()
	}
	return n, err
}

func (a *arriving) more() {
	next := time.Now().Add(formFileSilence)
	if next.After(a.end) {
		next = a.end
	}
	_ = a.deadline(next)
}

// OnFormFile sets the handlers of /_live/form-file and /_live/form-file-drop; call it before serving.
func (s *Server) OnFormFile(h FormFileHandlers) { s.form.files.FormFileHandlers = h }

func (s *Server) formFilePost(w http.ResponseWriter, r *http.Request, rawTok string) (Submitter, string, bool) {
	by, pageID, ok := s.formPost(w, r, rawTok)
	if !ok {
		return by, "", false
	}
	ff := &s.form.files
	ff.once.Do(func() {
		ff.perIP = ratelimit.New(filePerIPMinute, time.Minute, s.now)
		ff.perUser = ratelimit.New(filePerUserMinute, time.Minute, s.now)
		ff.perDay = ratelimit.New(filePerIPDay, 24*time.Hour, s.now)
		ff.perDayTotal = ratelimit.New(filePerIPDayTotal, 24*time.Hour, s.now)
		ff.bySender = map[string]int{}
	})
	return by, pageID, s.formAllow(w, r, by, pageID, ff.perUser, ff.perIP)
}

// formFile takes multipart/form-data with the part visit, which visitors need, before the part file.
func (s *Server) formFile(w http.ResponseWriter, r *http.Request, rawTok string) {
	by, pageID, ok := s.formFilePost(w, r, rawTok)
	if !ok {
		return
	}
	ff, field := &s.form.files, r.URL.Query().Get("field")
	if code, out := ff.Accepts(r.Context(), pageID, by, field); code != 0 {
		s.formReply(w, r, by, code, out)
		return
	}
	sender := strconv.FormatInt(by.UserID, 10)
	if by.Public {
		sender = ratelimit.ClientIP(r)
	}
	leave, ok := ff.enter(sender, by.Public)
	if !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, by.UserID, "đang có nhiều người gửi tệp, hãy thử lại sau ít phút")})
		return
	}
	defer leave()
	if by.Public && !(ff.perDay.Allow(sender+"|"+pageID) && ff.perDayTotal.Allow(sender)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, by.UserID, formFileShare)})
		return
	}
	in := &arriving{ReadCloser: r.Body, deadline: http.NewResponseController(w).SetReadDeadline, end: time.Now().Add(formFileTime)}
	_ = in.deadline(time.Now().Add(formFileStart))
	r.Body = http.MaxBytesReader(w, in, pages.MaxFormFileBytes+formFileOverhead)
	visit, name, body, err := formFilePart(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": s.say(r, by.UserID, FormFileUnreadable)})
		return
	}
	by.Visit = visit
	if by.Public && !formVisit.MatchString(visit) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": s.say(r, by.UserID, "hãy tải lại trang rồi chọn lại tệp")})
		return
	}
	in.file = true
	in.more()
	code, out := ff.Upload(r.Context(), pageID, by, FormUpload{Field: field, Name: name, Body: body})
	s.formReply(w, r, by, code, out)
}

func formFilePart(r *http.Request) (visit, name string, body io.Reader, err error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return "", "", nil, err
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			return "", "", nil, err
		}
		switch part.FormName() {
		case "visit":
			b, err := io.ReadAll(io.LimitReader(part, maxVisitBytes+1))
			if err != nil {
				return "", "", nil, err
			}
			visit = string(b)
		case "file":
			return visit, part.FileName(), part, nil
		default:
			return "", "", nil, errors.New("unexpected part")
		}
	}
}

func (s *Server) formFileDrop(w http.ResponseWriter, r *http.Request, rawTok string) {
	by, pageID, ok := s.formFilePost(w, r, rawTok)
	if !ok {
		return
	}
	var body struct {
		ID    string `json:"id"`
		Visit string `json:"visit"`
	}
	if !decodeBody(w, r, maxFormFileDrop, &body) {
		return
	}
	by.Visit = body.Visit
	code, out := s.form.files.Drop(r.Context(), pageID, by, body.ID)
	s.formReply(w, r, by, code, out)
}
