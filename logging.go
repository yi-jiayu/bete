package bete

import (
	"encoding/json"
	"log"

	"github.com/yi-jiayu/ted"
)

// logUpdate logs an update's ID, the user who sent it and what they did, and nothing else. In particular, it never
// logs message text, queries, names or locations.
func logUpdate(u ted.Update) {
	var user *ted.User
	switch {
	case u.Message != nil:
		user = u.Message.From
	case u.CallbackQuery != nil:
		user = &u.CallbackQuery.From
	case u.InlineQuery != nil:
		user = &u.InlineQuery.From
	case u.ChosenInlineResult != nil:
		user = &u.ChosenInlineResult.From
	}
	var userID int64
	var username string
	if user != nil {
		userID = user.ID
		if user.Username != "" {
			username = "@" + user.Username
		}
	}
	log.Printf("update %d user %d %s action %s", u.ID, userID, username, updateAction(u))
}

// updateAction describes what an update asks the bot to do, without revealing its content.
func updateAction(u ted.Update) string {
	switch {
	case u.Message != nil:
		return messageAction(u.Message)
	case u.CallbackQuery != nil:
		var data CallbackData
		if err := json.Unmarshal([]byte(u.CallbackQuery.Data), &data); err != nil {
			return "callback:invalid"
		}
		switch data.Type {
		case callbackRefresh, callbackResend, callbackAddFavourite, callbackSaveFavourite, callbackFavourites,
			callbackDeleteFavourites, callbackDeleteFavourite, callbackShowFavourites, callbackHideFavourites,
			callbackTour, callbackAbout, callbackNearbyETA:
			return "callback:" + data.Type
		default:
			return "callback:unknown"
		}
	case u.InlineQuery != nil:
		return "inline_query"
	case u.ChosenInlineResult != nil:
		return "chosen_inline_result"
	default:
		return "unknown"
	}
}

func messageAction(m *ted.Message) string {
	if m.Location != nil {
		return "location"
	}
	if m.Text == "" {
		return "non_text"
	}
	if cmd, _ := m.CommandAndArgs(); cmd != "" {
		switch cmd {
		case commandStart, commandFavourites, commandAbout, commandVersion, commandETA, commandTour, commandPrivacy, commandRecap:
			return "command:" + cmd
		}
		if isBusStopCodeCommand(cmd) {
			return "command:code"
		}
		return "command:invalid"
	}
	if m.ReplyToMessage != nil {
		return "reply"
	}
	return "text"
}
