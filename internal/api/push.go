package api

import (
	"fmt"
	"net/http"
	"slices"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// providerOf maps a device platform to the server-side provider that sends to it.
var providerOf = map[string]string{"fcm": "fcm", "apns": "apns", "apns_sandbox": "apns"}

func readDevice(r *http.Request) (platform, token string, err error) {
	var in struct{ Platform, Token string }
	if err := readJSON(r, &in); err != nil {
		return "", "", err
	}
	if _, ok := providerOf[in.Platform]; !ok {
		return "", "", fmt.Errorf("%w: platform must be fcm, apns or apns_sandbox", pages.ErrInvalid)
	}
	if len(in.Token) == 0 || len(in.Token) > 4096 {
		return "", "", fmt.Errorf("%w: token must be 1-4096 characters", pages.ErrInvalid)
	}
	return in.Platform, in.Token, nil
}

func (a api) registerDevice(r *http.Request, u auth.User) (int, any, error) {
	platform, token, err := readDevice(r)
	if err != nil {
		return 0, nil, err
	}
	if !slices.Contains(a.d.Push, providerOf[platform]) {
		return 0, nil, fmt.Errorf("%w: push via %s is not enabled on this server", pages.ErrInvalid, providerOf[platform])
	}
	return http.StatusNoContent, nil, a.d.Devices.Register(r.Context(), u.ID, u.Session, platform, token)
}

// unregisterDevice works even when the provider is off, so a device can always leave.
func (a api) unregisterDevice(r *http.Request, u auth.User) (int, any, error) {
	platform, token, err := readDevice(r)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Devices.Unregister(r.Context(), u.ID, platform, token)
}
