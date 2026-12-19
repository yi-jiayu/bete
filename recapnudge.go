package bete

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yi-jiayu/ted"
)

// recapNudgeMinDays is how many days of the year a user must have checked a
// bus stop to be told about their recap, so that nobody is sent to a nearly empty one.
const recapNudgeMinDays = 5

// ActiveDayCounter says how much a user used the bot in a year.
type ActiveDayCounter interface {
	ActiveDays(ctx context.Context, userID int64, year int) (int, error)
}

// RecapNoticeMessage is the direct message telling a user their recap is ready.
// via says how they are being reached, and ends up in the link so views can be
// attributed to it.
func RecapNoticeMessage(userID int64, year int, recapURL, via string) ted.SendMessageRequest {
	return ted.SendMessageRequest{
		ChatID: userID,
		Text:   fmt.Sprintf("🎉 Your %d on Bus Eta Bot is ready: how many buses you waited for, your most-waited stops and more.", year),
		ReplyMarkup: ted.InlineKeyboardMarkup{
			InlineKeyboard: [][]ted.InlineKeyboardButton{{{
				Text: fmt.Sprintf("See your %d recap", year),
				URL:  recapURL + "?src=" + url.QueryEscape(via),
			}}},
		},
	}
}

// ParseUserIDs parses a comma-separated list of Telegram user IDs, such as
// "123,456". Spaces around IDs and empty entries are ignored.
func ParseUserIDs(s string) (map[int64]bool, error) {
	ids := map[int64]bool{}
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		id, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid user ID %q", f)
		}
		ids[id] = true
	}
	return ids, nil
}

// isForbidden is whether Telegram refused to let the bot message the user, e.g.
// because they blocked it or have never started a chat with it.
func isForbidden(err error) bool {
	res, ok := err.(ted.Response)
	return ok && res.ErrorCode == 403
}

// maybeNudgeRecap sends the user a one-time message about their recap, if
// they're due one: it's the right time of year, they used the bot enough, and
// they haven't been told already. It is meant to be called once the reply to
// whatever the user did has been sent.
func (b Bete) maybeNudgeRecap(ctx context.Context, userID int64) {
	if b.Notices == nil || b.Recaps == nil || b.RecapURL == "" {
		return
	}
	if len(b.RecapPilot) > 0 && !b.RecapPilot[userID] {
		return
	}
	now := b.Clock.Now()
	if !NudgeActive(now) {
		return
	}
	year := RecapYear(now)
	days, err := b.Recaps.ActiveDays(ctx, userID, year)
	if err != nil {
		captureError(ctx, err)
		return
	}
	if days < recapNudgeMinDays {
		return
	}
	notice := RecapNotice(year)
	claimed, err := b.Notices.Claim(ctx, userID, notice, "nudge")
	if err != nil {
		captureError(ctx, err)
		return
	}
	if !claimed {
		return
	}
	if _, err := b.Telegram.Do(RecapNoticeMessage(userID, year, b.RecapURL, "nudge")); err != nil {
		if err := b.Notices.Unclaim(ctx, userID, notice); err != nil {
			captureError(ctx, err)
		}
		if !isForbidden(err) {
			captureError(ctx, err)
		}
	}
}

// BlastResult counts what happened to each user in a blast.
type BlastResult struct {
	// Sent users were messaged.
	Sent int
	// Skipped users had been messaged already, e.g. by the nudge since the list was made.
	Skipped int
	// Failed users couldn't be messaged and can still be nudged later.
	Failed int
}

// BlastRecapNotice messages each user about their year's recap, unless they
// have been already, pausing between messages to stay well within Telegram's
// rate limits. Users it can't reach are left unclaimed.
func BlastRecapNotice(ctx context.Context, tg Telegram, notices NoticeRepository, userIDs []int64, year int, recapURL string, pause time.Duration) (BlastResult, error) {
	var res BlastResult
	notice := RecapNotice(year)
	for _, userID := range userIDs {
		claimed, err := notices.Claim(ctx, userID, notice, "blast")
		if err != nil {
			return res, err
		}
		if !claimed {
			res.Skipped++
			continue
		}
		if _, err := tg.Do(RecapNoticeMessage(userID, year, recapURL, "blast")); err != nil {
			if err := notices.Unclaim(ctx, userID, notice); err != nil {
				return res, err
			}
			res.Failed++
		} else {
			res.Sent++
		}
		time.Sleep(pause)
	}
	return res, nil
}
