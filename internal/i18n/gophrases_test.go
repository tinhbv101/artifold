package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var goUIFiles = []string{
	"../web/*.go", "../push/worker.go", "../channels/send.go", "../digest/*.go", "../audit/audit.go",
	"../automations/rule.go", "../pages/review.go", "../pages/read_confirm.go", "../pages/freshness.go", "../notify/approval.go", "../notify/handover.go", "../notify/reminders.go", "../notify/bulk.go", "../pages/bulk.go", "../pages/handover.go", "../templates/templates.go",
	"../live/board.go", "../live/sheet/model.go", "../live/design/model.go", "../live/doc/doc.go", "../live/tasks/tasks.go",
	"../live/form/form.go", "../live/form/quiz*.go", "../live/db/db.go", "../live/dashboard/dashboard.go", "../glossary/glossary.go", "../glossary/text.go", "../notify/event.go", "../teamevents/*.go", "../notify/timeoff.go", "../timeoff/*.go", "../notify/goals.go", "../goals/*.go", "../paths/*.go",
}

func TestEveryGoUIStringHasEnglish(t *testing.T) {
	var files []string
	for _, pat := range goUIFiles {
		m, err := filepath.Glob(pat)
		if err != nil || len(m) == 0 {
			t.Fatalf("%s: %v", pat, err)
		}
		files = append(files, m...)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || !vietnamese.MatchString(s) || strings.HasPrefix(lit.Value, "`") {
				return true
			}
			if _, ok := phrasesEN[s]; ok {
				return true
			}
			if _, ok := messagesEN[s]; ok {
				return true
			}
			t.Errorf("%s: %q has no English phrase or message", fs.Position(lit.Pos()), s)
			return true
		})
	}
}
