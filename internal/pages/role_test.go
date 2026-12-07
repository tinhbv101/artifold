package pages

import (
	"errors"
	"testing"
)

func TestEffectiveRole(t *testing.T) {
	tests := []struct {
		name        string
		owner, user int64
		share, team Role
		want        Role
	}{
		{"owner", 1, 1, RoleNone, RoleNone, RoleOwner},
		{"owner ignores shares", 1, 1, RoleView, RoleEdit, RoleOwner},
		{"share view + team edit", 1, 2, RoleView, RoleEdit, RoleEdit},
		{"share edit + team view", 1, 2, RoleEdit, RoleView, RoleEdit},
		{"team view only", 1, 2, RoleNone, RoleView, RoleView},
		{"none + none", 1, 2, RoleNone, RoleNone, RoleNone},
	}
	for _, tt := range tests {
		if got := EffectiveRole(tt.owner, tt.user, tt.share, tt.team); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestParseRole(t *testing.T) {
	tests := []struct {
		in      string
		want    Role
		wantErr bool
	}{
		{"view", RoleView, false},
		{"edit", RoleEdit, false},
		{"owner", RoleNone, true},
		{"", RoleNone, true},
		{"VIEW", RoleNone, true},
	}
	for _, tt := range tests {
		got, err := ParseRole(tt.in)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("ParseRole(%q) = %v, %v", tt.in, got, err)
		}
		if tt.wantErr && !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseRole(%q) err = %v, want ErrInvalid", tt.in, err)
		}
		if !tt.wantErr && got.String() != tt.in {
			t.Errorf("String() = %q, want %q", got.String(), tt.in)
		}
	}
	if RoleNone >= RoleView || RoleView >= RoleEdit || RoleEdit >= RoleOwner {
		t.Error("roles must be ordered none < view < edit < owner")
	}
}
