package domain

import (
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	Attending = "Да, приду"
	Declined  = "К сожалению, не смогу"
	Unsure    = "Пока не знаю"
	Sober     = "Я не пью алкоголь"
)

var Attendance = []string{Attending, Declined, Unsure}
var YesNo = []string{"Да", "Нет"}
var Drinks = []string{"Водка", "Виски", "Вино", Sober}

type Reply struct {
	Confirmation string   `json:"-"`
	Linked       bool     `json:"-"`
	Name         string   `json:"name"`
	Attendance   string   `json:"attendance"`
	Transfer     *string  `json:"transfer"`
	Drinks       []string `json:"drinks"`
	Allergies    *string  `json:"allergies"`
	Wishes       string   `json:"wishes"`
}

func TextOK(s string, max int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= max
}

func (r Reply) Valid() bool {
	if !TextOK(r.Name, 100) || !slices.Contains(Attendance, r.Attendance) || r.Drinks == nil {
		return false
	}
	if r.Attendance != Attending {
		return r.Transfer == nil && len(r.Drinks) == 0 && r.Allergies == nil && r.Wishes == ""
	}
	if r.Transfer == nil || !slices.Contains(YesNo, *r.Transfer) || utf8.RuneCountInString(r.Wishes) > 1000 {
		return false
	}
	if r.Allergies != nil && !TextOK(*r.Allergies, 1000) {
		return false
	}
	for i, drink := range r.Drinks {
		if !slices.Contains(Drinks, drink) || slices.Contains(r.Drinks[:i], drink) || (drink == Sober && len(r.Drinks) > 1) {
			return false
		}
	}
	return true
}
