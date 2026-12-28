package notify

import "teampages/internal/i18n"

// KindTimeOff tells someone that an administrator changed the days they are away. It has no page; its Ref says what was
// done, never which days. Outside this app it goes out as an automation notice, which the installed phone apps know.
const KindTimeOff = "time_off"

// What a KindTimeOff note tells.
const (
	TimeOffAdded   = "added"
	TimeOffChanged = "changed"
	TimeOffDeleted = "deleted"
)

// TimeOffPath is the app path a KindTimeOff note opens.
const TimeOffPath = "/time-off"

var timeOffTexts = map[string]string{
	TimeOffAdded:   "{0} đã thêm ngày vắng cho bạn",
	TimeOffChanged: "{0} đã sửa ngày vắng của bạn",
	TimeOffDeleted: "{0} đã xoá ngày vắng của bạn",
}

// TimeOffNote is the note for a person whose days were changed.
func TimeOffNote(what string, actorID, userID int64) Note {
	return Note{UserID: userID, ActorID: actorID, Kind: KindTimeOff, Ref: what}
}

// TimeOffText is what a KindTimeOff note says; "" for other kinds.
func TimeOffText(lang string, n Note, actor string) string {
	text := timeOffTexts[n.Ref]
	if n.Kind != KindTimeOff || text == "" {
		return ""
	}
	return i18n.Phrase(lang, text, actor)
}
