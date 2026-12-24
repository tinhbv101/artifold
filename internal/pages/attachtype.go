package pages

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
)

const (
	typeDocx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	typeXlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	typePptx = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
)

var attachmentExts = map[string][]string{
	"application/pdf": {".pdf"},
	"image/png":       {".png"},
	"image/jpeg":      {".jpg", ".jpeg"},
	"image/webp":      {".webp"},
	"image/gif":       {".gif"},
	"text/plain":      {".txt"},
	"text/csv":        {".csv"},
	"text/markdown":   {".md"},
	"application/zip": {".zip"},
	typeDocx:          {".docx"},
	typeXlsx:          {".xlsx"},
	typePptx:          {".pptx"},
}

var errAttachmentType = fmt.Errorf("%w: chỉ nhận PDF, ảnh PNG/JPEG/WebP/GIF, TXT, CSV, MD, DOCX, XLSX, PPTX hoặc ZIP", ErrInvalid)

var markupInText = [][]byte{[]byte("<script"), []byte("<html"), []byte("<svg"), []byte("<iframe"), []byte("<body"), []byte("<!doctype")}

// detectAttachment names the allowed type of the file at fp from its bytes, and returns name with that type's extension.
func detectAttachment(fp, name string) (string, string, error) {
	f, err := os.Open(fp)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	head := make([]byte, 4096)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", "", err
	}
	head = head[:n]
	ext := strings.ToLower(path.Ext(name))
	var ct string
	switch sniffed, _, _ := strings.Cut(http.DetectContentType(head), ";"); sniffed {
	case "application/pdf", "image/png", "image/jpeg", "image/webp", "image/gif":
		ct = sniffed
	case "application/zip":
		if ct, err = officeType(f); err != nil {
			return "", "", err
		}
	case "text/plain":
		ct = map[string]string{".txt": "text/plain", ".csv": "text/csv", ".md": "text/markdown"}[ext]
		if ct == "" || !plainText(head) {
			return "", "", errAttachmentType
		}
	default:
		return "", "", errAttachmentType
	}
	for _, e := range attachmentExts[ct] {
		if e == ext {
			return ct, name, nil
		}
	}
	return ct, name + attachmentExts[ct][0], nil
}

func plainText(head []byte) bool {
	lower := bytes.ToLower(bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n"))
	if bytes.HasPrefix(lower, []byte("<")) || bytes.HasPrefix(lower, []byte("#!")) {
		return false
	}
	for _, m := range markupInText {
		if bytes.Contains(lower, m) {
			return false
		}
	}
	return true
}

func officeType(f *os.File) (string, error) {
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err != nil {
		return "", errAttachmentType
	}
	var types bool
	ct := "application/zip"
	for _, e := range zr.File {
		switch {
		case e.Name == "[Content_Types].xml":
			types = true
		case strings.HasPrefix(e.Name, "word/"):
			ct = typeDocx
		case strings.HasPrefix(e.Name, "xl/"):
			ct = typeXlsx
		case strings.HasPrefix(e.Name, "ppt/"):
			ct = typePptx
		}
	}
	if !types {
		return "application/zip", nil
	}
	return ct, nil
}
