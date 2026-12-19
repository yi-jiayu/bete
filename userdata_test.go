package bete

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLUserDataRepository(t *testing.T) {
	tx := getDatabaseTx()
	defer tx.Rollback()

	user, other := randomInt64ID(), randomInt64ID()
	for _, id := range []int64{user, other} {
		_, err := tx.Exec(`insert into favourites (user_id, name, query) values ($1, 'Home', '96049 5'), ($1, 'Work', '01012')`, id)
		require.NoError(t, err)
		_, err = tx.Exec(`insert into user_activity (user_id, type, ts, data) values
($1, 'eta_refresh', '2026-03-01T08:00:00Z', '{"stop_id": "96049"}'),
($1, 'eta_request_message', '2026-02-01T08:00:00Z', '{"stop_id": "01012"}')`, id)
		require.NoError(t, err)
	}
	now := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	repo := SQLUserDataRepository{DB: tx, Clock: &fixedClock{t: now}}

	export, err := repo.Export(context.Background(), user)
	require.NoError(t, err)
	assert.Equal(t, user, export.UserID)
	assert.Equal(t, now, export.ExportedAt)
	assert.Equal(t, []ExportedFavorite{{"Home", "96049 5"}, {"Work", "01012"}}, export.Favourites)
	require.Len(t, export.Activity, 2)
	assert.Equal(t, "eta_request_message", export.Activity[0].Type, "activity is in time order")
	assert.JSONEq(t, `{"stop_id": "96049"}`, string(export.Activity[1].Data))

	deleted, err := repo.Delete(context.Background(), user)
	require.NoError(t, err)
	assert.Equal(t, DeletedUserData{Favourites: 2, Activity: 2}, deleted)

	export, err = repo.Export(context.Background(), user)
	require.NoError(t, err)
	assert.Empty(t, export.Favourites)
	assert.Empty(t, export.Activity)

	export, err = repo.Export(context.Background(), other)
	require.NoError(t, err)
	assert.Len(t, export.Favourites, 2, "other users' data is untouched")
	assert.Len(t, export.Activity, 2)
}

func TestSQLUserDataRepository_EmptyExportHasArrays(t *testing.T) {
	tx := getDatabaseTx()
	defer tx.Rollback()
	repo := SQLUserDataRepository{DB: tx, Clock: RealClock{}}
	export, err := repo.Export(context.Background(), randomInt64ID())
	require.NoError(t, err)
	assert.NotNil(t, export.Favourites)
	assert.NotNil(t, export.Activity)
}
