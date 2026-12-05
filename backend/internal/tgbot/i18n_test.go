package tgbot

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/botlang"
	"github.com/sanedidi/unitedmfl/backend/internal/media"
)

// Every text the bots translate must have a Russian line in botlang/ru.go,
// with the same format verbs.
func TestBotTextsTranslated(t *testing.T) {
	var texts []string
	// string literals passed to the translators
	files, _ := filepath.Glob("*.go")
	more, _ := filepath.Glob("../media/*.go")
	files = append(append(files, more...), "../api/media.go")
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var name string
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				name = fn.Name
			case *ast.SelectorExpr:
				if x, ok := fn.X.(*ast.Ident); ok {
					name = x.Name + "." + fn.Sel.Name
				}
			}
			arg := -1
			switch name {
			case "tr", "trf", "botlang.T", "botlang.F":
				arg = 1
			case "t", "answer":
				arg = 0
			}
			if arg < 0 || arg >= len(call.Args) {
				return true
			}
			if lit, ok := call.Args[arg].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil && s != "" {
					texts = append(texts, s)
				}
			}
			return true
		})
	}
	// constants and tables translated where they are used
	texts = append(texts, textGreeting, textNoAccess, textNotOwn, textAddedHint, textLoggedOut, btnMatches, btnPhone,
		btnPlan, btnReport, mediaGreeting, mediaNoAccess,
		"⏰ Qachon joylaysiz va nima sababdan kechikadi? Bitta xabar bilan yozing — admin ko‘radi.", "⏰ Kechikadi", "❌ Qila olmaydi",
		media.ErrDone.Error(), media.ErrNoTask.Error(), media.ErrNoLink.Error(), media.ErrComment.Error(), media.ErrBadDay.Error(), media.ErrNotReady.Error(), media.ErrDuplicate.Error())
	for _, m := range []map[string]string{statusLabel, periodLabel, eventLabel, periodDone} {
		for _, v := range m {
			texts = append(texts, v)
		}
	}
	for _, k := range append(append([]kind(nil), kinds...), shootoutKinds...) {
		texts = append(texts, k.label, k.prompt)
	}
	for _, steps := range nextPeriods {
		for _, s := range steps {
			texts = append(texts, s.label)
		}
	}
	verbs := regexp.MustCompile(`%(\[\d+\])?[dsv%]`)
	for _, s := range texts {
		if !botlang.Has(s) {
			t.Errorf("no Russian text for %q", s)
			continue
		}
		ru := botlang.T(botlang.RU, s)
		if a, b := len(verbs.FindAllString(s, -1)), len(verbs.FindAllString(ru, -1)); a != b {
			t.Errorf("format verbs differ: %q → %q", s, ru)
		}
	}
	if len(texts) < 150 {
		t.Fatalf("only %d texts found — the scan is broken", len(texts))
	}
}

func TestLanguageScreens(t *testing.T) {
	ru := withLang(context.Background(), botlang.RU)
	uz := withLang(context.Background(), botlang.UZ)
	if got := tr(ru, "⬅️ Orqaga"); got != "⬅️ Назад" {
		t.Errorf("ru: %q", got)
	}
	if got := tr(uz, "⬅️ Orqaga"); got != "⬅️ Orqaga" {
		t.Errorf("uz: %q", got)
	}
	if !isButton("📋 Мой план", btnPlan) || !isButton(btnPlan, btnPlan) || isButton("x", btnPlan) {
		t.Error("isButton")
	}
	if got := media.HumanDayIn(botlang.RU, "2026-12-05"); got != "5 декабря, суббота" {
		t.Errorf("HumanDayIn: %q", got)
	}
	d := &matchDetail{Match: match{ID: 1, Status: "scheduled"}}
	text, kb := consoleScreen(ru, d, "home", func() time.Time { return time.Now() })
	if !strings.Contains(text, "Не начался") || !strings.Contains(text, "Не определена") {
		t.Errorf("console ru: %s", text)
	}
	// Bullitality comes first (it is played before the kick-off), then the start
	if kb.Rows[0][0].Text != "🥅 Начать Bullitality" || kb.Rows[1][0].Text != "▶️ Начать матч" {
		t.Errorf("console ru buttons: %+v", kb.Rows)
	}
	if b := (&Bot{mode: ModeMedia}).commands(botlang.RU); b[0]["description"] != "Медиаплан команды" {
		t.Errorf("commands: %v", b)
	}
	// an API error comes back in Russian through the shared API dictionary
	if got := botlang.T(botlang.RU, "Jamoada faol o‘yinchi yo‘q"); got != "В команде нет активных игроков" {
		t.Errorf("httpx fallback: %q", got)
	}
}
