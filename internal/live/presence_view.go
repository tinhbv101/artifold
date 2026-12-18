package live

import (
	"errors"
	"math"
	"regexp"
)

const (
	minViewZoom = 0.01
	maxViewZoom = 10
)

var clientIDRe = regexp.MustCompile(`^[0-9a-f]{1,16}$`)

type viewport struct {
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Z        float64 `json:"z"`
	Artboard string  `json:"artboard,omitempty"`
	Follow   string  `json:"follow,omitempty"`
}

func (v *viewport) valid() error {
	if v == nil {
		return nil
	}
	if math.Abs(v.X) > maxStyleNumber || math.Abs(v.Y) > maxStyleNumber || v.Z < minViewZoom || v.Z > maxViewZoom {
		return errors.New("vùng nhìn không hợp lệ")
	}
	if v.Artboard != "" && !ValidID(v.Artboard) {
		return errors.New("mã artboard không hợp lệ")
	}
	if v.Follow != "" && !clientIDRe.MatchString(v.Follow) {
		return errors.New("mã kết nối không hợp lệ")
	}
	return nil
}
