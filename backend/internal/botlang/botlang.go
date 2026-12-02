// Package botlang is the interface language of the Telegram bots.
//
// Texts are written in Uzbek (the source language). A chat that picked Russian
// gets them through the ru dictionary (ru.go); anything missing there goes
// through the API dictionary (httpx.Translate), and an unknown text stays in
// Uzbek.
package botlang

import (
	"fmt"

	"github.com/sanedidi/unitedmfl/backend/internal/httpx"
)

const (
	UZ = "uz"
	RU = "ru"
)

// Norm returns "ru" for Russian and "uz" for everything else.
func Norm(lang string) string {
	if lang == RU {
		return RU
	}
	return UZ
}

// T translates an Uzbek text to lang.
func T(lang, s string) string {
	if lang != RU || s == "" {
		return s
	}
	if v, ok := ru[s]; ok {
		return v
	}
	return httpx.Translate(RU, s)
}

// F is fmt.Sprintf over a translated format.
func F(lang, format string, a ...any) string {
	return fmt.Sprintf(T(lang, format), a...)
}

// Has reports whether the bot dictionary has a Russian text for s.
func Has(s string) bool {
	_, ok := ru[s]
	return ok
}

var (
	weekdaysUZ = [...]string{"yakshanba", "dushanba", "seshanba", "chorshanba", "payshanba", "juma", "shanba"}
	weekdaysRU = [...]string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"}
	monthsUZ   = [...]string{"", "yanvar", "fevral", "mart", "aprel", "may", "iyun", "iyul", "avgust", "sentabr", "oktabr", "noyabr", "dekabr"}
	monthsRU   = [...]string{"", "января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}
)

// Day is a date in words: "5-dekabr, shanba" / "5 декабря, суббота".
func Day(lang string, day, month, weekday int) string {
	if month < 1 || month > 12 || weekday < 0 || weekday > 6 {
		return ""
	}
	if lang == RU {
		return fmt.Sprintf("%d %s, %s", day, monthsRU[month], weekdaysRU[weekday])
	}
	return fmt.Sprintf("%d-%s, %s", day, monthsUZ[month], weekdaysUZ[weekday])
}
