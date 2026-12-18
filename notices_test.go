package bete

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLNoticeRepository(t *testing.T) {
	tx := getDatabaseTx()
	defer tx.Rollback()
	r := SQLNoticeRepository{DB: tx}
	ctx := context.Background()
	userID := randomInt64ID()

	claimed, err := r.Claim(ctx, userID, "recap-2026", "blast")
	require.NoError(t, err)
	assert.True(t, claimed)

	var via string
	require.NoError(t, tx.QueryRow(`select via from user_notices where user_id = $1 and notice = 'recap-2026'`, userID).Scan(&via))
	assert.Equal(t, "blast", via)

	claimed, err = r.Claim(ctx, userID, "recap-2026", "nudge")
	require.NoError(t, err)
	assert.False(t, claimed, "a user is claimed once per notice")

	claimed, err = r.Claim(ctx, userID, "recap-2027", "nudge")
	require.NoError(t, err)
	assert.True(t, claimed, "other notices are independent")

	require.NoError(t, r.Unclaim(ctx, userID, "recap-2026"))
	claimed, err = r.Claim(ctx, userID, "recap-2026", "nudge")
	require.NoError(t, err)
	assert.True(t, claimed)
}
