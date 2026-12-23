package web

import (
	"time"

	"teampages/internal/i18n"
)

var (
	whenLayouts     = map[string]string{i18n.VI: "02/01/2006 · 15:04", i18n.EN: "Jan 2, 2006 · 15:04"}
	dayLayouts      = map[string]string{i18n.VI: "02/01/2006", i18n.EN: "Jan 2, 2006"}
	shortDayLayouts = map[string]string{i18n.VI: "02/01", i18n.EN: "Jan 2"}
)

// ago renders t relative to now for list cards; older than a week falls back to a date.
func ago(lang string, now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return i18n.T(lang, "ago.now")
	case d < time.Hour:
		return i18n.T(lang, "ago.minutes", int(d/time.Minute))
	case d < 24*time.Hour:
		return i18n.T(lang, "ago.hours", int(d/time.Hour))
	case d < 7*24*time.Hour:
		return i18n.T(lang, "ago.days", int(d/(24*time.Hour)))
	case t.Year() == now.Year():
		return t.Format(shortDayLayouts[lang])
	}
	return t.Format(dayLayouts[lang])
}
