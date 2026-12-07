package pages

import (
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
)

// isFileField accepts "files[]" too, the array spelling many HTTP clients use.
func isFileField(name string) bool { return name == "files" || name == "files[]" }

// ReadUpload streams a multipart body into memory: Part.FileName drops folders, so the raw filename is used.
func ReadUpload(r *http.Request) (map[string]string, []File, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, uploadErr(err)
	}
	fields := map[string]string{}
	var files []File
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return fields, files, nil
		}
		if err != nil {
			return nil, nil, uploadErr(err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, nil, uploadErr(err)
		}
		_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if err != nil {
			log.Printf("upload: %v", err)
			return nil, nil, fmt.Errorf("%w: bad file name", ErrInvalid)
		}
		switch name := part.FormName(); {
		case isFileField(name) && params["filename"] != "":
			files = append(files, File{Path: params["filename"], Data: data})
		case !isFileField(name):
			fields[name] = string(data)
		}
	}
}

func uploadErr(err error) error {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return err
	}
	log.Printf("upload: %v", err)
	return fmt.Errorf("%w: bad upload", ErrInvalid)
}
