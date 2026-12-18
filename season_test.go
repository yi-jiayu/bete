package bete

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRecapYear(t *testing.T) {
	assert.Equal(t, 2026, RecapYear(time.Date(2027, 11, 30, 23, 59, 0, 0, sgt)))
	assert.Equal(t, 2027, RecapYear(time.Date(2027, 12, 1, 0, 0, 0, 0, sgt)))
	assert.Equal(t, 2027, RecapYear(time.Date(2027, 12, 31, 23, 59, 0, 0, sgt)))
	assert.Equal(t, 2027, RecapYear(time.Date(2028, 1, 15, 12, 0, 0, 0, sgt)))
	// Midnight in Singapore is still the previous day in UTC.
	assert.Equal(t, 2027, RecapYear(time.Date(2027, 11, 30, 16, 0, 0, 0, time.UTC)))
}

func TestNudgeActive(t *testing.T) {
	assert.True(t, NudgeActive(time.Date(2026, 12, 20, 0, 0, 0, 0, sgt)))
	assert.True(t, NudgeActive(time.Date(2027, 1, 31, 23, 59, 0, 0, sgt)))
	assert.True(t, NudgeActive(time.Date(2027, 1, 1, 0, 0, 0, 0, sgt)))
	assert.False(t, NudgeActive(time.Date(2026, 12, 19, 23, 59, 0, 0, sgt)))
	assert.False(t, NudgeActive(time.Date(2027, 2, 1, 0, 0, 0, 0, sgt)))
	assert.False(t, NudgeActive(time.Date(2027, 6, 1, 0, 0, 0, 0, sgt)))
}

func TestRecapNotice(t *testing.T) {
	assert.Equal(t, "recap-2026", RecapNotice(2026))
}
