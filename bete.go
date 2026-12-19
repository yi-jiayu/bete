package bete

import (
	"context"
	"fmt"
	"time"

	"github.com/pkg/errors"
	"github.com/yi-jiayu/datamall/v3"
	"github.com/yi-jiayu/ted"
)

type Clock interface {
	Now() time.Time
}

type RealClock struct{}

func (c RealClock) Now() time.Time {
	return time.Now()
}

type DataMall interface {
	GetBusArrival(busStopCode string, serviceNo string) (datamall.BusArrival, error)
}

type Telegram interface {
	Do(request ted.Request) (ted.Response, error)
	DoMulti(requests ...ted.Request) ([]ted.Response, error)
}

type Bete struct {
	Version                string
	StreetViewStaticAPIKey string

	Clock        Clock
	BusStops     BusStopRepository
	Favourites   FavouriteRepository
	UserActivity *UserActivityRepository
	DataMall     DataMall
	Telegram     Telegram

	// Notices, Recaps and RecapURL together enable telling users about their
	// recap. Leave them unset to turn that off.
	Notices  NoticeRepository
	Recaps   ActiveDayCounter
	RecapURL string
	// RecapPilot and RecapPercent roll the nudge out gradually. If either is
	// set, only the users in RecapPilot, plus those whose user ID mod 100 is
	// below RecapPercent, are nudged. If neither is, everyone is.
	RecapPilot   map[int64]bool
	RecapPercent int
}

func (b Bete) HandleUpdate(ctx context.Context, u ted.Update) {
	logUpdate(u)
	switch {
	case u.Message != nil:
		telegramUpdatesTotal.WithLabelValues("message").Inc()

		b.HandleMessage(ctx, u.Message)
	case u.CallbackQuery != nil:
		telegramUpdatesTotal.WithLabelValues("callback_query").Inc()

		b.HandleCallbackQuery(ctx, u.CallbackQuery)
	case u.InlineQuery != nil:
		telegramUpdatesTotal.WithLabelValues("inline_query").Inc()

		b.HandleInlineQuery(ctx, u.InlineQuery)
	case u.ChosenInlineResult != nil:
		telegramUpdatesTotal.WithLabelValues("chosen_inline_result").Inc()

		b.HandleChosenInlineResult(ctx, u.ChosenInlineResult)
	}
}

// send makes a request to the Telegram Bot API.
func (b Bete) send(ctx context.Context, req ted.Request) {
	_, err := b.Telegram.Do(req)
	if err != nil {
		if ted.IsMessageNotModified(err) {
			return
		}
		captureError(ctx, errors.WithStack(err))
	}
}

func (b Bete) etaMessageText(ctx context.Context, stopID string, filter []string, format Format) (string, error) {
	t := b.Clock.Now()
	var errMsg string
	arrivals, err := b.DataMall.GetBusArrival(stopID, "")
	if err != nil {
		captureError(ctx, err)
		errMsg = "Error getting bus arrivals from LTA DataMall"
		if datamallErr, ok := err.(*datamall.Error); ok {
			errMsg += fmt.Sprintf(" (HTTP status %d)", datamallErr.StatusCode)
		}
	}
	var stop BusStop
	stop, err = b.BusStops.Find(stopID)
	if err != nil {
		if err != ErrNotFound {
			captureError(ctx, err)
		}
		stop = BusStop{ID: stopID}
	}
	info := ArrivalInfo{
		Stop:     stop,
		Time:     t,
		Services: arrivals.Services,
		Filter:   filter,
		ErrMsg:   errMsg,
	}
	return FormatArrivals(info, format)
}
