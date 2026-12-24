package notify

import (
	"context"
	"log"
)

const (
	// These kinds tell someone about their own account; they have no page and Ref is the name of the passkey or device.
	KindPasskey        = "passkey"
	KindPasskeyRemoved = "passkey_removed"
	KindPasskeyClone   = "passkey_clone"
	KindNewDevice      = "new_device"
)

// PasskeyText is the phrase for a note about someone's own account, with its Ref as {0}, or "" for other kinds.
func PasskeyText(kind string) string {
	switch kind {
	case KindPasskey:
		return "Passkey “{0}” vừa được thêm vào tài khoản của bạn"
	case KindPasskeyRemoved:
		return "Passkey “{0}” vừa bị gỡ khỏi tài khoản của bạn"
	case KindPasskeyClone:
		return "Đã chặn một lần đăng nhập bằng passkey “{0}” vì passkey này có thể đã bị sao chép. Hãy gỡ passkey này rồi thêm passkey mới. Nếu bạn không vừa đăng nhập, hãy báo quản trị viên."
	case KindNewDevice:
		return "Tài khoản của bạn vừa được đăng nhập trên một thiết bị mới ({0}). Nếu không phải bạn, hãy kết thúc phiên đó."
	}
	return ""
}

// AccountPath is where someone acts on a note about their own account.
func AccountPath(kind string) string {
	if kind == KindNewDevice {
		return "/settings/devices"
	}
	return "/settings/passkeys"
}

// NewDevice tells userID that someone signed in as them from a device, such as "Chrome, macOS", not seen before.
func (s *Service) NewDevice(ctx context.Context, userID int64, device string) {
	s.passkey(ctx, userID, KindNewDevice, device)
}

// PasskeyAdded tells userID that a passkey called name can now sign in as them.
func (s *Service) PasskeyAdded(ctx context.Context, userID int64, name string) {
	s.passkey(ctx, userID, KindPasskey, name)
}

// PasskeyRemoved tells userID that their passkey called name is gone, whoever removed it.
func (s *Service) PasskeyRemoved(ctx context.Context, userID int64, name string) {
	s.passkey(ctx, userID, KindPasskeyRemoved, name)
}

// PasskeyCloned tells userID that a sign-in was refused because their passkey called name may be cloned.
func (s *Service) PasskeyCloned(ctx context.Context, userID int64, name string) {
	s.passkey(ctx, userID, KindPasskeyClone, name)
}

func (s *Service) passkey(ctx context.Context, userID int64, kind, name string) {
	if err := s.insert(ctx, []Note{{UserID: userID, ActorID: userID, Kind: kind, Ref: name}}); err != nil {
		log.Printf("notify %s of user %d: %v", kind, userID, err)
	}
}
