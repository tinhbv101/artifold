package ai

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
)

// Kind classifies a failure so the user sees a plain Vietnamese message, never the provider's text.
type Kind int

const (
	KindUpstream Kind = iota
	KindKey
	KindQuota
	KindModel
	KindTimeout
	KindBusy
	KindNoKey
	KindRate
	KindBlocked
	KindInput
)

type Error struct {
	Kind   Kind
	Status int
	Detail string
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindKey:
		return "Khoá API không hợp lệ hoặc không có quyền, hãy kiểm tra lại trong Cài đặt › Trợ lý AI."
	case KindQuota:
		return "Khoá API đã hết hạn mức hoặc bị giới hạn tốc độ ở nhà cung cấp, hãy thử lại sau."
	case KindModel:
		return "Không tìm thấy mô hình này, hãy kiểm tra tên mô hình trong Cài đặt › Trợ lý AI."
	case KindTimeout:
		return "Nhà cung cấp AI không trả lời kịp, hãy thử lại."
	case KindBusy:
		return "Nhà cung cấp AI đang quá tải, hãy thử lại sau ít phút."
	case KindNoKey:
		return "Bạn chưa thêm khoá AI. Vào Cài đặt › Trợ lý AI để thêm khoá của bạn."
	case KindRate:
		return "Bạn dùng trợ lý AI quá nhanh, hãy chờ một chút rồi thử lại."
	case KindBlocked:
		if e.Detail != "" {
			return e.Detail
		}
		return "Địa chỉ máy chủ AI không được phép."
	case KindInput:
		return e.Detail
	}
	if e.Status > 0 {
		return fmt.Sprintf("Nhà cung cấp AI trả lỗi (mã %d), hãy thử lại sau.", e.Status)
	}
	return "Không kết nối được tới nhà cung cấp AI, hãy thử lại sau."
}

func IsKind(err error, k Kind) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == k
}

func blockedErr(detail string) error { return &Error{Kind: KindBlocked, Detail: detail} }

func inputErr(detail string) error { return &Error{Kind: KindInput, Detail: detail} }

// statusError maps an HTTP status (and a provider error code read from the body) to a Kind; the body never reaches the user.
func statusError(status int, body []byte) error {
	switch {
	case status == 401 || status == 403:
		return &Error{Kind: KindKey, Status: status}
	case status == 400 && strings.Contains(string(body), "API_KEY_INVALID"):
		return &Error{Kind: KindKey, Status: status}
	case status == 402 || status == 429:
		return &Error{Kind: KindQuota, Status: status}
	case status == 404:
		return &Error{Kind: KindModel, Status: status}
	case status == 503 || status == 529:
		return &Error{Kind: KindBusy, Status: status}
	}
	return &Error{Kind: KindUpstream, Status: status}
}

// streamError maps an error reported inside an event stream by its type or code.
func streamError(typ string, code int) error {
	switch {
	case typ == "authentication_error" || typ == "permission_error" || code == 401 || code == 403:
		return &Error{Kind: KindKey}
	case typ == "rate_limit_error" || typ == "insufficient_quota" || typ == "billing_error" || code == 402 || code == 429:
		return &Error{Kind: KindQuota}
	case typ == "not_found_error" || typ == "model_not_found" || code == 404:
		return &Error{Kind: KindModel}
	case typ == "overloaded_error" || code == 503 || code == 529:
		return &Error{Kind: KindBusy}
	}
	return &Error{Kind: KindUpstream}
}

// mapTransport turns a client error into an *Error so URLs (and anything else in *url.Error) never reach logs or users.
func mapTransport(ctx context.Context, err error) error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return &Error{Kind: KindTimeout}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return &Error{Kind: KindUpstream}
}
