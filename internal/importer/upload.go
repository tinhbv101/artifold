package importer

import (
	"errors"
	"io"
	"net/http"
)

// ReadUpload streams the multipart field "file" of r, refusing more than max bytes.
func ReadUpload(r *http.Request, max int64) (string, []byte, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return "", nil, ErrFormat
	}
	for {
		part, err := mr.NextPart()
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			return "", nil, ErrTooLarge
		case err != nil:
			return "", nil, ErrFormat
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part, max+1))
		if errors.As(err, &tooBig) || int64(len(data)) > max {
			return "", nil, ErrTooLarge
		}
		if err != nil {
			return "", nil, ErrFormat
		}
		return part.FileName(), data, nil
	}
}
