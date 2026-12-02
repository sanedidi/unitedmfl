package media

import (
	"strings"
	"testing"
	"time"
)

func TestParseLink(t *testing.T) {
	cases := []struct {
		in, team, link, kind, account string
		ok                            bool
	}{
		{"https://www.instagram.com/reel/DCx7Lq2abc/?igsh=xyz", "@primexi.uz", "https://www.instagram.com/reel/DCx7Lq2abc/", "reel", "unknown", true},
		{"tayyor: instagram.com/p/C9xK2abcd/", "primexi.uz", "https://www.instagram.com/p/C9xK2abcd/", "post", "unknown", true},
		{"https://instagram.com/primexi.uz/p/C9xK2abcd", "https://www.instagram.com/PrimeXI.uz/", "https://www.instagram.com/p/C9xK2abcd/", "post", "match", true},
		{"https://instagram.com/bydfans_uz/reel/C9xK2abcd", "@byd.uz", "https://www.instagram.com/reel/C9xK2abcd/", "reel", "mismatch", true},
		{"https://www.instagram.com/stories/lions.uz/3412345678901234567", "lions.uz", "https://www.instagram.com/stories/lions.uz/3412345678901234567/", "story", "match", true},
		{"https://m.instagram.com/reels/AbCdEf123/", "", "https://www.instagram.com/reel/AbCdEf123/", "reel", "unknown", true},
		{"https://t.me/unitedmfl/12", "", "", "", "", false},
		{"instagram.com/primexi.uz", "", "", "", "", false},
		{"salom", "", "", "", "", false},
	}
	for _, c := range cases {
		link, ch, ok := ParseLink(c.in, c.team)
		if ok != c.ok || link != c.link || ch.Kind != c.kind || ch.Account != c.account {
			t.Errorf("%q: got %q %+v %v; want %q %s %s %v", c.in, link, ch, ok, c.link, c.kind, c.account, c.ok)
		}
	}
}

func TestOffsetsAndRivals(t *testing.T) {
	offs := []int{-10, -9, -8}
	for pos, want := range []int{-10, -9, -8, -7, -6} {
		if got := OffsetFor(offs, pos); got != want {
			t.Errorf("pos %d: %d, want %d", pos, got, want)
		}
	}
	if got := OffsetFor([]int{0, 0, 0}, 4); got != 0 {
		t.Errorf("same day for every team: %d", got)
	}
	r := Rivals([]int64{11, 22, 33}, 1)
	if len(r) != 2 || r[0] != 11 || r[1] != 33 {
		t.Errorf("rivals of the 2nd team: %v", r)
	}
}

func TestStateAndDays(t *testing.T) {
	for _, c := range []struct{ status, due, want string }{
		{"done", "2026-11-01", "done"}, {"review", "2026-11-01", "review"},
		{"todo", "2026-11-27", "overdue"}, {"todo", "2026-11-28", "today"}, {"todo", "2026-11-29", "upcoming"},
		{"returned", "2026-11-29", "returned"}, {"returned", "2026-11-27", "overdue"},
	} {
		if got := State(c.status, c.due, "2026-11-28"); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.status, c.due, got, c.want)
		}
	}
	if d := AddDays("2026-12-05", -10); d != "2026-11-25" {
		t.Errorf("AddDays: %s", d)
	}
	if n := DaysBetween("2026-12-05", "2026-12-07"); n != 2 {
		t.Errorf("DaysBetween: %d", n)
	}
	// 19:30 UTC is already 00:30 of the next day in Tashkent
	if d := Today(time.Date(2026, 11, 28, 19, 30, 0, 0, time.UTC)); d != "2026-11-29" {
		t.Errorf("Today in Tashkent: %s", d)
	}
	if HumanDay("2026-12-05") != "5-dekabr, shanba" {
		t.Errorf("HumanDay: %s", HumanDay("2026-12-05"))
	}
	if TeamHandle("https://www.instagram.com/PrimeXI.uz/?hl=ru") != "primexi.uz" || TeamHandle("@lions") != "lions" || TeamHandle("") != "" {
		t.Error("TeamHandle")
	}
}

func TestReportTexts(t *testing.T) {
	if got := ReportTexts("uz", nil, "2026-11-29"); got != nil {
		t.Fatalf("no plans: %v", got)
	}
	rows := []TeamProgress{
		{PlanID: 1, GroupCode: "A", FinalDate: "2026-11-27", Team: "Alfa", Done: 7, Total: 7, Started: true},
		{PlanID: 1, GroupCode: "A", FinalDate: "2026-11-27", Team: "Beta <b>", Done: 5, Total: 7, Overdue: 2, Started: true},
		{PlanID: 1, GroupCode: "A", FinalDate: "2026-11-27", Team: "Gamma", Done: 3, Total: 7, Review: 1, Started: true},
		{PlanID: 2, GroupCode: "C", FinalDate: "2026-12-05", Team: "Delta", Total: 7, Overdue: 1, Started: true},
		{PlanID: 2, GroupCode: "C", FinalDate: "2026-12-05", Team: "Epsilon", Total: 7}, // its first task is still ahead
		{PlanID: 3, GroupCode: "D", FinalDate: "2026-12-06", Team: "Zeta", Total: 7},
	}
	parts := ReportTexts("uz", rows, "2026-11-29")
	if len(parts) != 1 {
		t.Fatalf("parts: %d", len(parts))
	}
	want := "📊 <b>Media reja — jamoalar hisoboti, 29.11</b>\n\nMavsum bo‘yicha: <b>15 / 42</b> bajarildi (35%)\nKechikkan: 3\nTekshiruvda: 1\n\n" +
		"<b>Guruh A</b> · final 27.11\n✅ Alfa — <b>7 / 7</b>\n⚠️ Beta &lt;b&gt; — <b>5 / 7</b> · 2 kechikdi\n• Gamma — <b>3 / 7</b> · 1 tekshiruvda\n\n" +
		"<b>Guruh C</b> · final 05.12\n⚠️ Delta — <b>0 / 7</b> · 1 kechikdi\n• Epsilon — <b>0 / 7</b>\n\n" +
		"Hali boshlanmagan: Guruh D (final 06.12)"
	if parts[0] != want {
		t.Fatalf("report:\n%s\nwant:\n%s", parts[0], want)
	}
	// a long season is split by groups, never inside one
	var many []TeamProgress
	for i := 0; i < 60; i++ {
		for _, team := range []string{"Birinchi jamoa nomi", "Ikkinchi jamoa nomi", "Uchinchi jamoa nomi"} {
			many = append(many, TeamProgress{PlanID: int64(i + 1), GroupCode: "G", FinalDate: "2026-11-27", Team: team, Done: 2, Total: 7, Overdue: 3, Review: 1, Started: true})
		}
	}
	parts = ReportTexts("uz", many, "2026-11-29")
	if len(parts) < 2 {
		t.Fatalf("long report in one message: %d bytes", len(parts[0]))
	}
	for i, p := range parts {
		if len(p) > reportPart || (i > 0 && !strings.HasPrefix(p, "<b>Guruh G</b>")) || strings.Count(p, "Uchinchi") != strings.Count(p, "<b>Guruh G</b>") {
			t.Fatalf("part %d: %d bytes\n%s", i, len(p), p)
		}
	}
}
