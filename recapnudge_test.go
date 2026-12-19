package bete

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/yi-jiayu/ted"
)

type fakeNotices struct {
	claimed   map[string]string
	unclaimed []string
}

func (f *fakeNotices) Claim(_ context.Context, userID int64, notice, via string) (bool, error) {
	key := fmt.Sprintf("%s/%d", notice, userID)
	if f.claimed == nil {
		f.claimed = map[string]string{}
	}
	if _, ok := f.claimed[key]; ok {
		return false, nil
	}
	f.claimed[key] = via
	return true, nil
}

func (f *fakeNotices) Unclaim(_ context.Context, userID int64, notice string) error {
	delete(f.claimed, fmt.Sprintf("%s/%d", notice, userID))
	f.unclaimed = append(f.unclaimed, notice)
	return nil
}

type fakeActiveDays map[int64]int

func (f fakeActiveDays) ActiveDays(_ context.Context, userID int64, _ int) (int, error) {
	return f[userID], nil
}

// nudgeBete is a Bete that has just replied to a typed ETA request at the given time.
func nudgeBete(t *testing.T, now time.Time, userID int64, days int) (Bete, *fakeNotices, func()) {
	b, finish := newMockBete(t)
	notices := &fakeNotices{}
	b.Notices = notices
	b.Recaps = fakeActiveDays{userID: days}
	b.RecapURL = "https://example.com/recap"
	b.Clock.(*MockClock).EXPECT().Now().Return(now).AnyTimes()
	return b, notices, finish
}

func TestBete_maybeNudgeRecap_SendsOnce(t *testing.T) {
	userID := randomInt64ID()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, sgt)
	b, notices, finish := nudgeBete(t, now, userID, 5)
	defer finish()

	b.Telegram.(*MockTelegram).EXPECT().Do(ted.SendMessageRequest{
		ChatID: userID,
		Text:   "🎉 Thanks for using Bus Eta Bot! Curious about your year of bus rides? Check out your 2026 recap!",
		ReplyMarkup: ted.InlineKeyboardMarkup{InlineKeyboard: [][]ted.InlineKeyboardButton{{{
			Text: "Take a look",
			URL:  "https://example.com/recap",
		}}}},
	}).Return(ted.Response{}, nil).Times(1)

	b.maybeNudgeRecap(context.Background(), userID)
	b.maybeNudgeRecap(context.Background(), userID)
	assert.Equal(t, 1, len(notices.claimed))
}

func TestBete_maybeNudgeRecap_ForgetsFailedSends(t *testing.T) {
	userID := randomInt64ID()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, sgt)
	b, notices, finish := nudgeBete(t, now, userID, 5)
	defer finish()

	b.Telegram.(*MockTelegram).EXPECT().Do(gomock.Any()).Return(ted.Response{}, ted.Response{ErrorCode: 403, Description: "Forbidden: bot can't initiate conversation with a user"})

	b.maybeNudgeRecap(context.Background(), userID)
	assert.Empty(t, notices.claimed, "the user can be nudged again once they have started a chat with the bot")
	assert.Equal(t, []string{"recap-2026"}, notices.unclaimed)
}

func TestBete_maybeNudgeRecap_Skips(t *testing.T) {
	userID := randomInt64ID()
	for name, tc := range map[string]struct {
		now  time.Time
		days int
	}{
		"before the window": {time.Date(2026, 12, 19, 9, 0, 0, 0, sgt), 50},
		"after the window":  {time.Date(2027, 2, 1, 9, 0, 0, 0, sgt), 50},
		"too little use":    {time.Date(2026, 12, 22, 9, 0, 0, 0, sgt), 4},
	} {
		t.Run(name, func(t *testing.T) {
			b, notices, finish := nudgeBete(t, tc.now, userID, tc.days)
			defer finish()
			b.maybeNudgeRecap(context.Background(), userID)
			assert.Empty(t, notices.claimed)
		})
	}
}

func TestBete_maybeNudgeRecap_NextYear(t *testing.T) {
	userID := randomInt64ID()
	b, notices, finish := nudgeBete(t, time.Date(2027, 12, 21, 9, 0, 0, 0, sgt), userID, 5)
	defer finish()
	b.Telegram.(*MockTelegram).EXPECT().Do(gomock.Any()).DoAndReturn(func(req ted.Request) (ted.Response, error) {
		assert.Contains(t, req.(ted.SendMessageRequest).Text, "your 2027 recap")
		return ted.Response{}, nil
	})
	b.maybeNudgeRecap(context.Background(), userID)
	assert.Equal(t, 1, len(notices.claimed))
}

func TestBete_HandleTextMessage_NudgesRecapAfterReply(t *testing.T) {
	userID := randomInt64ID()
	chatID := randomInt64ID()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, sgt)
	b, notices, finish := nudgeBete(t, now, userID, 20)
	defer finish()

	stop := buildBusStop()
	arrivals := buildDataMallBusArrival()
	eta := ted.SendMessageRequest{
		ChatID: chatID,
		Text: must(formatArrivalsSummary(ArrivalInfo{
			Stop:     stop,
			Time:     now,
			Services: arrivals.Services,
		})).(string),
		ParseMode:   "HTML",
		ReplyMarkup: etaMessageReplyMarkup(stop.ID, nil, FormatSummary),
	}
	b.BusStops.(*MockBusStopRepository).EXPECT().Find(stop.ID).Return(stop, nil)
	b.Favourites.(*MockFavouriteRepository).EXPECT().Find(gomock.Any(), gomock.Any()).Return("")
	b.DataMall.(*MockDataMall).EXPECT().GetBusArrival(stop.ID, "").Return(arrivals, nil)
	gomock.InOrder(
		b.Telegram.(*MockTelegram).EXPECT().Do(eta).Return(ted.Response{}, nil),
		b.Telegram.(*MockTelegram).EXPECT().Do(RecapNoticeMessage(userID, 2026, "https://example.com/recap")).Return(ted.Response{}, nil),
	)

	b.HandleUpdate(context.Background(), ted.Update{Message: &ted.Message{
		From: &ted.User{ID: userID},
		Chat: ted.Chat{ID: chatID},
		Text: stop.ID,
	}})
	assert.Equal(t, 1, len(notices.claimed))
}

func TestBlastRecapNotice(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	tg := NewMockTelegram(ctrl)
	notices := &fakeNotices{}
	reachable, blocked, alreadyTold := randomInt64ID(), randomInt64ID(), randomInt64ID()
	_, _ = notices.Claim(context.Background(), alreadyTold, "recap-2026", "nudge")

	tg.EXPECT().Do(RecapNoticeMessage(reachable, 2026, "https://example.com/recap")).Return(ted.Response{}, nil)
	tg.EXPECT().Do(RecapNoticeMessage(blocked, 2026, "https://example.com/recap")).Return(ted.Response{}, ted.Response{ErrorCode: 403})

	res, err := BlastRecapNotice(context.Background(), tg, notices, []int64{reachable, blocked, alreadyTold}, 2026, "https://example.com/recap", 0)
	assert.NoError(t, err)
	assert.Equal(t, BlastResult{Sent: 1, Skipped: 1, Failed: 1}, res)
	assert.Equal(t, "blast", notices.claimed[fmt.Sprintf("recap-2026/%d", reachable)])
	assert.NotContains(t, notices.claimed, fmt.Sprintf("recap-2026/%d", blocked))
}

func TestBete_maybeNudgeRecap_OnlyPilotUsers(t *testing.T) {
	userID := randomInt64ID()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, sgt)

	t.Run("others are not nudged", func(t *testing.T) {
		b, notices, finish := nudgeBete(t, now, userID, 5)
		defer finish()
		b.RecapPilot = map[int64]bool{userID + 1: true}
		b.Telegram.(*MockTelegram).EXPECT().Do(gomock.Any()).Times(0)

		b.maybeNudgeRecap(context.Background(), userID)
		assert.Empty(t, notices.claimed, "they can still be nudged once the pilot is over")
	})
	t.Run("pilot users are", func(t *testing.T) {
		b, _, finish := nudgeBete(t, now, userID, 5)
		defer finish()
		b.RecapPilot = map[int64]bool{userID: true}
		b.Telegram.(*MockTelegram).EXPECT().Do(gomock.Any()).Return(ted.Response{}, nil).Times(1)

		b.maybeNudgeRecap(context.Background(), userID)
	})
}

func TestParseUserIDs(t *testing.T) {
	ids, err := ParseUserIDs(" 123, 456 ,,")
	assert.NoError(t, err)
	assert.Equal(t, map[int64]bool{123: true, 456: true}, ids)

	ids, err = ParseUserIDs("")
	assert.NoError(t, err)
	assert.Empty(t, ids, "unset means everyone")

	_, err = ParseUserIDs("123;456")
	assert.Error(t, err)
}

func TestBete_inRecapRollout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pilot   map[int64]bool
		percent int
		in, out []int64
	}{
		{"everyone by default", nil, 0, []int64{1, 99, 100}, nil},
		{"only pilot users", map[int64]bool{7: true}, 0, []int64{7}, []int64{1, 104}},
		{"a percentage by user ID", nil, 5, []int64{100, 104, 1203}, []int64{5, 99, 1250}},
		{"pilot users and a percentage", map[int64]bool{7: true}, 5, []int64{7, 104}, []int64{5}},
		{"all of them", nil, 100, []int64{1, 99}, nil},
	} {
		b := Bete{RecapPilot: tc.pilot, RecapPercent: tc.percent}
		for _, id := range tc.in {
			assert.True(t, b.inRecapRollout(id), "%s: %d", tc.name, id)
		}
		for _, id := range tc.out {
			assert.False(t, b.inRecapRollout(id), "%s: %d", tc.name, id)
		}
	}
}

func TestParsePercent(t *testing.T) {
	for s, want := range map[string]int{"": 0, "5": 5, " 100 ": 100, "0": 0} {
		got, err := ParsePercent(s)
		assert.NoError(t, err, s)
		assert.Equal(t, want, got, s)
	}
	for _, s := range []string{"5%", "-1", "101", "five"} {
		_, err := ParsePercent(s)
		assert.Error(t, err, s)
	}
}
