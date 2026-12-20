package tgbot

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sanedidi/unitedmfl/backend/internal/auth"
)

func TestBoardReloadButton(t *testing.T) {
	answer, called := `{"online":true}`, ""
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = r.Method + " " + r.URL.Path
		_, _ = w.Write([]byte(answer))
	})
	b := New(Options{Token: "TEST", Tokens: auth.NewIssuer([]byte("test-secret-test-secret-test-secret!!"), time.Hour), API: api})
	op := &operator{UserID: 1, Role: "operator", Name: "Op"}
	toast, alert, err := b.dispatch(context.Background(), op, 1, 1, "O")
	if err != nil || alert || !strings.Contains(toast, "qayta yuklanadi") || called != "POST /api/v1/admin/board/reload" {
		t.Fatalf("%q alert=%v err=%v called=%q", toast, alert, err, called)
	}
	answer = `{"online":false}`
	if toast, alert, err = b.dispatch(context.Background(), op, 1, 1, "O"); err != nil || !alert || !strings.Contains(toast, "topilmadi") {
		t.Fatalf("no screen: %q alert=%v err=%v", toast, alert, err)
	}
	// the button is in the console in every state of a match
	for _, st := range []string{"scheduled", "live", "finished"} {
		_, kb := consoleScreen(context.Background(), &matchDetail{Match: match{ID: 1, Status: st, Period: "1H"}}, "home", time.Now)
		found := false
		for _, row := range kb.Rows {
			for _, x := range row {
				found = found || x.Data == "O"
			}
		}
		if !found {
			t.Errorf("%s: no reload button", st)
		}
	}
}
