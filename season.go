package bete

import (
	"fmt"
	"time"
)

// RecapYear is the year whose recap is in season at now. From 1 December that
// is the current year, which fills up until it ends; otherwise it is the
// previous year, which is complete. Years are in SGT.
func RecapYear(now time.Time) int {
	t := now.In(sgt)
	if t.Month() == time.December {
		return t.Year()
	}
	return t.Year() - 1
}

// NudgeActive is whether users are being told about their recap at now: from
// 20 December to the end of January, in SGT.
func NudgeActive(now time.Time) bool {
	t := now.In(sgt)
	return t.Month() == time.January || (t.Month() == time.December && t.Day() >= 20)
}

// RecapNotice is the key under which a user's one-time message about the recap
// for year is recorded in user_notices.
func RecapNotice(year int) string {
	return fmt.Sprintf("recap-%d", year)
}
