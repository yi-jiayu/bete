package bete

import (
	"context"
	"encoding/json"
)

type EtaRequestMessageActivity struct {
	StopID string   `json:"stop_id"`
	Filter []string `json:"filter"`
}

func (a EtaRequestMessageActivity) name() string {
	return "eta_request_message"
}

type NonEtaMessageActivity struct{}

func (a NonEtaMessageActivity) name() string {
	return "non_eta_message"
}

type EtaRefreshActivity struct {
	StopID          string   `json:"stop_id"`
	Filter          []string `json:"filter"`
	Format          string   `json:"format"`
	IsInlineMessage bool     `json:"is_inline_message"`
}

func (a EtaRefreshActivity) name() string {
	return "eta_refresh"
}

type EtaResendActivity struct {
	StopID string   `json:"stop_id"`
	Filter []string `json:"filter"`
	Format string   `json:"format"`
}

func (a EtaResendActivity) name() string {
	return "eta_resend"
}

type InlineQueryActivity struct {
	Query string `json:"query"`
}

func (a InlineQueryActivity) name() string {
	return "inline_query"
}

type InlineQueryResultSelectedActivity struct {
	ResultID string `json:"result_id"`
}

func (a InlineQueryResultSelectedActivity) name() string {
	return "inline_query_result_selected"
}

type FavouriteAddedActivity struct{}

type FavouriteRemovedActivity struct{}

type FavouriteEtaRequestedActivity struct {
	StopID string `json:"stop_id"`
}

type LocationQueryActivity struct{}

func (a LocationQueryActivity) name() string {
	return "location_query"
}

type LocationQueryResultSelectedActivity struct {
	StopID string `json:"stop_id"`
}

func (a LocationQueryResultSelectedActivity) name() string {
	return "location_query_result_selected"
}

// RecapViewedActivity is a user loading their recap. Source is how they got
// there: "blast", "nudge" or "direct".
type RecapViewedActivity struct {
	Year   int    `json:"year"`
	Source string `json:"source"`
}

func (a RecapViewedActivity) name() string {
	return "recap_viewed"
}

// RecapStoryActivity is a user finishing, skipping or replaying the story
// cards at the start of their recap. Card is the index of the card they were on.
type RecapStoryActivity struct {
	Year  int    `json:"year"`
	Event string `json:"event"`
	Card  int    `json:"card"`
}

func (a RecapStoryActivity) name() string {
	return "recap_story"
}

type Activity interface {
	name() string
}
type UserActivityRepository struct {
	DB Conn
}

func (r *UserActivityRepository) Record(ctx context.Context, userID int64, activity Activity) error {
	if r == nil {
		return nil
	}
	data, err := json.Marshal(activity)
	if err != nil {
		return err
	}
	_, err = r.DB.Exec(`insert into user_activity (user_id, type, data) values ($1, $2, $3)`, userID, activity.name(), data)
	return err
}
