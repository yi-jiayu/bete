package bete

import (
	"context"
	"encoding/json"
	"time"

	"github.com/pkg/errors"
)

// UserDataExport is everything stored about one user.
type UserDataExport struct {
	UserID     int64              `json:"user_id"`
	ExportedAt time.Time          `json:"exported_at"`
	Favourites []ExportedFavorite `json:"favourites"`
	Activity   []ExportedActivity `json:"activity"`
}

type ExportedFavorite struct {
	Name  string `json:"name"`
	Query string `json:"query"`
}

type ExportedActivity struct {
	Type string          `json:"type"`
	Time time.Time       `json:"time"`
	Data json.RawMessage `json:"data"`
}

// DeletedUserData counts the rows removed by a deletion.
type DeletedUserData struct {
	Favourites int
	Activity   int
}

// UserDataRepository lets users get and delete everything stored about them.
type UserDataRepository interface {
	Export(ctx context.Context, userID int64) (UserDataExport, error)
	Delete(ctx context.Context, userID int64) (DeletedUserData, error)
}

// SQLUserDataRepository covers every table keyed by user: favourites and user_activity. A new table that stores user
// data must be added to both Export and Delete.
type SQLUserDataRepository struct {
	DB    Conn
	Clock Clock
}

func (r SQLUserDataRepository) Export(ctx context.Context, userID int64) (UserDataExport, error) {
	export := UserDataExport{
		UserID:     userID,
		ExportedAt: r.Clock.Now(),
		Favourites: []ExportedFavorite{},
		Activity:   []ExportedActivity{},
	}
	rows, err := r.DB.Query(`select name, query from favourites where user_id = $1 order by name`, userID)
	if err != nil {
		return export, errors.Wrap(err, "error querying favourites")
	}
	for rows.Next() {
		var f ExportedFavorite
		if err := rows.Scan(&f.Name, &f.Query); err != nil {
			rows.Close()
			return export, errors.Wrap(err, "error scanning favourite")
		}
		export.Favourites = append(export.Favourites, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return export, errors.Wrap(err, "error iterating favourites")
	}

	rows, err = r.DB.Query(`select type, ts, data from user_activity where user_id = $1 order by ts, id`, userID)
	if err != nil {
		return export, errors.Wrap(err, "error querying activity")
	}
	defer rows.Close()
	for rows.Next() {
		var a ExportedActivity
		var data []byte
		if err := rows.Scan(&a.Type, &a.Time, &data); err != nil {
			return export, errors.Wrap(err, "error scanning activity")
		}
		a.Data = data
		export.Activity = append(export.Activity, a)
	}
	if err := rows.Err(); err != nil {
		return export, errors.Wrap(err, "error iterating activity")
	}
	return export, nil
}

// Delete removes all of a user's rows in one statement, so it either deletes everything or nothing.
func (r SQLUserDataRepository) Delete(ctx context.Context, userID int64) (DeletedUserData, error) {
	var d DeletedUserData
	err := r.DB.QueryRow(`with f as (delete from favourites where user_id = $1 returning 1),
     a as (delete from user_activity where user_id = $1 returning 1)
select (select count(*) from f), (select count(*) from a)`, userID).Scan(&d.Favourites, &d.Activity)
	if err != nil {
		return d, errors.Wrap(err, "error deleting user data")
	}
	return d, nil
}
