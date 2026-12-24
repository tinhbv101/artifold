// Package filetext reads the words of attachments in the background, one file at a time, so that search finds them.
package filetext

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/importer"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

const (
	maxText     = 1 << 20
	readTimeout = 30 * time.Second
	pauseAfter  = 2 * time.Second
	idleEvery   = 10 * time.Minute
)

// PDFReader is thumbs.Service: it reads PDFs in the slot page previews use.
type PDFReader interface {
	ReadsPDF() bool
	ReadPDF(ctx context.Context, open func() (io.ReadCloser, error)) ([]string, error)
}

type Worker struct {
	files       *pages.Service
	pdf         PDFReader
	wake        chan struct{}
	pause, idle time.Duration
	pdfAfter    time.Time
}

func New(files *pages.Service, pdf PDFReader) *Worker {
	return &Worker{files: files, pdf: pdf, wake: make(chan struct{}, 1), pause: pauseAfter, idle: idleEvery}
}

// Wake makes Run look for new files at once.
func (w *Worker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run reads waiting files until ctx ends.
func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		f, ok, err := w.files.NextFile(ctx, w.pdf.ReadsPDF() && !time.Now().Before(w.pdfAfter))
		if err != nil && ctx.Err() == nil {
			log.Printf("file text: %v", err)
		}
		if !ok {
			select {
			case <-ctx.Done():
			case <-w.wake:
			case <-time.After(w.idle):
			}
			continue
		}
		if err := w.settle(ctx, f); err != nil {
			log.Printf("file text: attachment %d: %v", f.AttachmentID, err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(w.pause):
		}
	}
}

func (w *Worker) settle(ctx context.Context, f pages.FileRead) error {
	text, err := w.read(ctx, f)
	keep := context.WithoutCancel(ctx)
	switch {
	case err == nil:
		return w.files.StoreFileText(keep, f, text)
	case ctx.Err() != nil:
		return nil
	case errors.Is(err, errChrome):
		w.pdfAfter = time.Now().Add(w.idle)
		return errors.Join(err, w.files.PutBackFile(keep, f))
	case errors.Is(err, thumbs.ErrPDFNoAnswer):
		return err
	}
	return errors.Join(err, w.files.FailFile(keep, f))
}

var errChrome = errors.New("chrome cannot read PDFs now")

func (w *Worker) read(ctx context.Context, f pages.FileRead) (text string, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	file, err := w.files.OpenFileRead(f)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if f.IsPDF() {
		parts, err := w.pdf.ReadPDF(ctx, func() (io.ReadCloser, error) { return w.files.OpenFileRead(f) })
		if err != nil && !errors.Is(err, thumbs.ErrPDFUnreadable) && !errors.Is(err, thumbs.ErrPDFNoAnswer) {
			err = fmt.Errorf("%w: %w", errChrome, err)
		}
		return cut(strings.Join(parts, "\f")), err
	}
	b, err := io.ReadAll(io.LimitReader(file, pages.MaxAttachmentBytes))
	if err != nil {
		return "", err
	}
	tctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return importer.Text(tctx, f.ContentType, b, maxText)
}

func cut(s string) string {
	if len(s) <= maxText {
		return s
	}
	n := maxText
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
