// Package dailyreport asks people the same few questions on chosen days and shows the answers to them and to the author.
package dailyreport

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
	"teampages/internal/timeoff"
)

// Limits of one report, of the running reports of one author, of what they create in 24 hours, and of one list. A day with
// MaxPeople, MaxQuestions and MaxAnswer everywhere still fits in one document.
const (
	MaxTitle     = 120
	MaxQuestions = 5
	MaxQuestion  = 200
	MaxAnswer    = 1500
	MaxPeople    = 200
	MaxRunning   = 10
	MaxADay      = 10
	MaxListed    = 200
)

// Path is the app path of the reports.
const Path = notify.ReportsPath

// ErrStale refuses a change made from an older version of an answer or a report.
var ErrStale = errors.New("this has changed since it was read")

// Person is a member of a report.
type Person struct {
	ID          int64
	Name, Email string
}

// Report is a report as one reader may see it. Later are the questions from the day LaterFrom on, when they were changed.
// Mine tells the author, AuthorLeft that the author has gone and nobody can change the report any more. Next is when people
// are asked again, zero for a stopped one. Waiting means that the reader was asked and has not answered. People and Day are only filled by Get.
type Report struct {
	ID, Title     string
	WorkspaceID   int64
	WorkspaceName string
	Zone          string
	Minute        int
	Weekdays      []string
	Questions     []string
	Later         []string
	LaterFrom     string
	Author        string
	Mine          bool
	Stopped       bool
	AuthorLeft    bool
	Next          time.Time
	Waiting       bool
	Version       int64
	People        []Person
	Day           *Day

	mask   int
	author int64
	from   string
}

// Day is a day people were asked, with the questions of that day. Open means that answers may still change, until Ends or until the report
// is stopped.
// Prev and Next are the nearest other days the reader may see.
type Day struct {
	Day        string
	Questions  []string
	Open       bool
	Ends       time.Time
	Entries    []Entry
	Mine       *Entry
	Prev, Next string
}

// Entry is what one person answered; Answers is nil while there is nothing. Away means that they were not asked.
type Entry struct {
	Person
	Away    bool
	Answers []string
	Version int64
}

// Input is a new report. Time is "15:04" in Zone, Weekdays are "mon" to "sun". The author is asked only when among People.
// Once, when set, is a random word: the same report sent again with it by the same author gives back the first one.
type Input struct {
	Title, Zone, Time   string
	Weekdays, Questions []string
	Workspace           int64
	People              []int64
	Once                string
}

// Patch changes the fields that are set. New questions hold from the next day on. With Version it changes nothing once the
// report has another version.
type Patch struct {
	Title, Time         *string
	Weekdays, Questions *[]string
	People              *[]int64
	Version             *int64
}

// Pages makes the document of a day or a week.
type Pages interface {
	Create(ctx context.Context, u auth.User, title string, files []pages.File) (pages.Page, error)
	Delete(ctx context.Context, u auth.User, id string) error
}

// Live fills the document.
type Live interface {
	Update(ctx context.Context, userID int64, pageID, kind string, maxOps int, fn live.EditFunc) (int64, error)
}

// Deps are what the service needs. Push sends notes that are already stored.
type Deps struct {
	DB         *sql.DB
	Events     *teamevents.Service
	TimeOff    *timeoff.Service
	Pages      Pages
	Live       Live
	Notify     *notify.Store
	AdminEmail string
	Now        func() time.Time
	Push       func([]notify.Note)
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// PathOf is the app path of the report id.
func PathOf(id string) string { return Path + "/" + url.PathEscape(id) }

// Path is the app path of the report.
func (r Report) Path() string { return PathOf(r.ID) }

// Time is the hour people are asked, as "15:04".
func (r Report) Time() string { return clockText(r.Minute) }
