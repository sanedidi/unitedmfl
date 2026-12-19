package tgbot

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The match has one deck: the 1st half cards are not offered in the 2nd half.
func TestCardsScreenSecondHalf(t *testing.T) {
	codes := func(d *matchDetail) (home, away string) {
		_, kb := cardsScreen(context.Background(), d, time.Now())
		for _, row := range kb.Rows {
			for _, b := range row {
				if p := strings.Split(b.Data, ":"); p[0] == "C" && p[2] == "h" {
					home += p[3] + " "
				} else if p[0] == "C" {
					away += p[3] + " "
				}
			}
		}
		return
	}
	d := &matchDetail{Cards: []card{{Half: 1, Side: "home", Card: "plus"}, {Half: 1, Side: "away", Card: "penalty"}}}
	d.Match.Period = "1H"
	if h, a := codes(d); h != "plus freeze penalty blank " || a != h {
		t.Fatalf("1st half: %q %q", h, a)
	}
	d.Match.Period = "2H"
	if h, a := codes(d); h != "freeze blank " || a != h {
		t.Fatalf("2nd half: %q %q", h, a)
	}
	// both teams got the same card: three are left
	d.Cards[1].Card = "plus"
	if h, a := codes(d); h != "freeze penalty blank " || a != h {
		t.Fatalf("2nd half, three left: %q %q", h, a)
	}
}
