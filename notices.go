package bete

import (
	"context"

	"github.com/pkg/errors"
)

// NoticeRepository records which one-time messages each user has been sent.
type NoticeRepository interface {
	// Claim records that the user is being sent notice, via the given channel
	// (e.g. "blast" or "nudge"). It returns false if they already were.
	Claim(ctx context.Context, userID int64, notice, via string) (bool, error)
	// Unclaim forgets that the user was sent notice, e.g. because sending failed.
	Unclaim(ctx context.Context, userID int64, notice string) error
}

type SQLNoticeRepository struct {
	DB Conn
}

func (r SQLNoticeRepository) Claim(ctx context.Context, userID int64, notice, via string) (bool, error) {
	res, err := r.DB.Exec(`insert into user_notices (user_id, notice, via) values ($1, $2, $3) on conflict do nothing`, userID, notice, via)
	if err != nil {
		return false, errors.Wrap(err, "error claiming notice")
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, errors.Wrap(err, "error counting claimed notices")
	}
	return n == 1, nil
}

func (r SQLNoticeRepository) Unclaim(ctx context.Context, userID int64, notice string) error {
	if _, err := r.DB.Exec(`delete from user_notices where user_id = $1 and notice = $2`, userID, notice); err != nil {
		return errors.Wrap(err, "error unclaiming notice")
	}
	return nil
}
