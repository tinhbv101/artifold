package notify

import (
	"strconv"

	"teampages/internal/i18n"
)

// KindGoal reminds someone to say how their goals are going. It has no page and names no goal; its Ref counts them.
// Outside this app it goes out as an automation notice, which the installed phone apps know.
const KindGoal = "goal"

// GoalsPath is the app path of the goals; a KindGoal note opens the reader's own ones.
const GoalsPath = "/goals"

// GoalPath is the app path a KindGoal note opens.
const GoalPath = GoalsPath + "?mine=1"

// GoalNote is the weekly note for someone in charge of open goals.
func GoalNote(userID int64, open int) Note {
	return Note{UserID: userID, ActorID: userID, Kind: KindGoal, Ref: strconv.Itoa(open)}
}

// GoalText is what a KindGoal note says; "" for other kinds.
func GoalText(lang string, n Note) string {
	if n.Kind != KindGoal {
		return ""
	}
	return i18n.Phrase(lang, "Đến lúc cập nhật tình hình tuần này cho mục tiêu bạn phụ trách ({0})", n.Ref)
}
