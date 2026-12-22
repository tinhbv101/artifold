package i18n

import (
	"errors"
	"fmt"
	"testing"
)

func TestWrapKeepsTheBaseAndLocalizes(t *testing.T) {
	base := errors.New("invalid input")
	saved := phrasesEN
	phrasesEN = map[string]string{"sai {0}": "bad {0}"}
	defer func() { phrasesEN = saved }()
	err := fmt.Errorf("outer: %w", Wrap(base, "sai {0}", 3))
	if !errors.Is(err, base) {
		t.Fatal("base lost")
	}
	if got := Wrap(base, "sai {0}", 3).Error(); got != "invalid input: sai 3" {
		t.Fatalf("Error() = %q", got)
	}
	if got := Localize(err, EN); got != "invalid input: bad 3" {
		t.Fatalf("en = %q", got)
	}
	if got := Localize(errors.New("plain"), EN); got != "plain" {
		t.Fatalf("plain = %q", got)
	}
}
