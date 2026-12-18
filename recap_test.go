package bete

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sgtTime(month time.Month, day, hour, min int) time.Time {
	return time.Date(2026, month, day, hour, min, 0, 0, sgt)
}

func TestComputeRecap_Empty(t *testing.T) {
	r := ComputeRecap(nil, 2026)
	assert.Equal(t, 0, r.Waits)
	assert.Equal(t, -1, r.PeakHour)
	assert.Nil(t, r.LongestWait)
}

func TestComputeRecap(t *testing.T) {
	waits := []Wait{
		// 23:50 UTC on 31 Jan is 07:50 SGT on 1 Feb, a Sunday.
		{StopID: "A", StopDescription: "Stop A", Start: time.Date(2026, 1, 31, 23, 50, 0, 0, time.UTC), End: time.Date(2026, 1, 31, 23, 50, 0, 0, time.UTC), Events: 1},
		{StopID: "A", StopDescription: "Stop A", Start: sgtTime(2, 2, 9, 0), End: sgtTime(2, 2, 9, 5), Events: 4}, // Monday
		{StopID: "A", StopDescription: "Stop A", Start: sgtTime(2, 3, 9, 10), End: sgtTime(2, 3, 9, 10), Events: 1},
		{StopID: "B", StopDescription: "Stop B", Start: sgtTime(2, 3, 18, 0), End: sgtTime(2, 3, 18, 2), Events: 2},
		{StopID: "C", Start: sgtTime(3, 1, 0, 30), End: sgtTime(3, 1, 0, 30), Events: 1},
	}
	r := ComputeRecap(waits, 2026)

	assert.Equal(t, 5, r.Waits)
	assert.Equal(t, 9, r.Checks)
	assert.Equal(t, 3, r.SingleCheckWaits)
	assert.InDelta(t, 0.8, r.AvgRefreshesPerWait, 0.001, "(9 checks - 5 waits) / 5 waits")
	assert.Equal(t, 4, r.ActiveDays)
	assert.Equal(t, 3, r.DistinctStops)

	// The UTC 31 Jan wait lands in February, SGT.
	assert.Equal(t, 4, r.ByMonth[1])
	assert.Equal(t, 0, r.ByMonth[0])
	assert.Equal(t, 1, r.ByMonth[2])
	assert.Equal(t, 2, r.ByWeekday[6], "Sunday: 1 Feb and 1 Mar")
	assert.Equal(t, 1, r.ByWeekday[0], "Monday")
	assert.Equal(t, 1, r.ByHour[0])

	require.Len(t, r.ByDay, 365)
	assert.Equal(t, 1, r.ByDay[31], "1 Feb")
	assert.Equal(t, 2, r.ByDay[33], "3 Feb")
	assert.Equal(t, 1, r.ByDay[59], "1 Mar")

	assert.Equal(t, 9, r.PeakHour)
	assert.Equal(t, 2, r.BusiestDayWaits)
	assert.Equal(t, "2026-02-03", r.BusiestDay.Format("2006-01-02"))

	require.Len(t, r.TopStops, 3)
	assert.Equal(t, "A", r.TopStops[0].StopID)
	assert.Equal(t, "Stop A", r.TopStops[0].Description)
	assert.Equal(t, 3, r.TopStops[0].Waits)
	assert.Equal(t, "B", r.TopStops[1].StopID)

	require.NotNil(t, r.LongestWait)
	assert.Equal(t, 4, r.LongestWait.Events)
	assert.Equal(t, 5*time.Minute, r.LongestWait.Duration())
	assert.Equal(t, "2026-02-01", r.FirstSeen.Format("2006-01-02"))
}

func TestComputeRecap_TopStopsLimitedAndTiesStable(t *testing.T) {
	var waits []Wait
	for _, id := range []string{"7", "6", "5", "4", "3", "2", "1"} {
		waits = append(waits, Wait{StopID: id, Start: sgtTime(5, 1, 8, 0), End: sgtTime(5, 1, 8, 0), Events: 1})
	}
	r := ComputeRecap(waits, 2026)
	require.Len(t, r.TopStops, 5)
	assert.Equal(t, "1", r.TopStops[0].StopID)
	assert.Equal(t, "5", r.TopStops[4].StopID)
}

func TestComputeRecap_StopBreakdown(t *testing.T) {
	waits := []Wait{
		{StopID: "A", Start: sgtTime(2, 2, 9, 0), End: sgtTime(2, 2, 9, 0), Events: 1},   // Monday
		{StopID: "A", Start: sgtTime(2, 3, 9, 30), End: sgtTime(2, 3, 9, 30), Events: 1}, // Tuesday
		{StopID: "A", Start: sgtTime(3, 3, 18, 0), End: sgtTime(3, 3, 18, 0), Events: 1}, // Tuesday
	}
	r := ComputeRecap(waits, 2026)
	a := r.TopStops[0]
	assert.Equal(t, 3, a.Waits)
	assert.Equal(t, 2, a.ByHour[9])
	assert.Equal(t, 1, a.ByHour[18])
	assert.Equal(t, 1, a.ByWeekday[0])
	assert.Equal(t, 2, a.ByWeekday[1])
	assert.Equal(t, 2, a.ByMonth[1])
	assert.Equal(t, 1, a.ByMonth[2])
	assert.Equal(t, 1, a.ByDay[32], "3 Feb")
	assert.Equal(t, 1, a.ByDay[61], "3 Mar")
	assert.Equal(t, 0, r.OtherStops.Waits, "three or fewer stops need no catch-all")
}

func TestRecap_ChartData(t *testing.T) {
	var waits []Wait
	for i, id := range []string{"1", "2", "3", "4", "5", "6", "7"} {
		// Stop 1 is the most visited, with 7 waits, down to stop 7 with 1.
		for n := 0; n < 7-i; n++ {
			start := sgtTime(time.Month(i+1), n+1, 8+i, 0)
			waits = append(waits, Wait{StopID: id, StopDescription: "Stop " + id, Start: start, End: start, Events: 1})
		}
	}
	r := ComputeRecap(waits, 2026)
	d := r.ChartData()

	require.Len(t, d.Stops, 6, "the top 5 stops and the other stops")
	assert.Equal(t, "Stop 1", d.Stops[0].Name)
	assert.False(t, d.Stops[4].Other)
	assert.Equal(t, "Others", d.Stops[5].Name)
	assert.True(t, d.Stops[5].Other)

	// The other stops add up the stops ranked 6th and below: stop 6 has 2 waits, stop 7 has 1.
	var otherTotal int
	for _, n := range d.Stops[5].Months {
		otherTotal += n
	}
	assert.Equal(t, 3, otherTotal)
	assert.Equal(t, 2, d.Stops[5].Hours[13], "stop 6")
	assert.Equal(t, 1, d.Stops[5].Hours[14], "stop 7")

	// Slicing by stop and adding the slices back up gives the unsliced totals.
	var hours [24]int
	for _, s := range d.Stops {
		for h, n := range s.Hours {
			hours[h] += n
		}
	}
	assert.Equal(t, r.ByHour, hours)

	assert.Equal(t, 2026, d.Year)
	days := make([]int, 365)
	for _, s := range d.Stops {
		for i, n := range s.Days {
			days[i] += n
		}
	}
	assert.Equal(t, r.ByDay, days)

	require.Len(t, d.Charts, 3)
	assert.Equal(t, "hours", d.Charts[0].Key)
	assert.Len(t, d.Charts[0].Labels, 24)
	assert.Equal(t, "08:00", d.Charts[0].Names[8])
	assert.Equal(t, "weekdays", d.Charts[1].Key)
	assert.Equal(t, []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}, d.Charts[1].Labels)
	assert.Equal(t, "Sunday", d.Charts[1].Names[6])
	assert.Equal(t, "months", d.Charts[2].Key)
	assert.Equal(t, "Jan", d.Charts[2].Labels[0])
	assert.Equal(t, "December", d.Charts[2].Names[11])
}

func insertActivity(t *testing.T, tx Conn, userID int64, typ string, ts time.Time, data string) {
	t.Helper()
	_, err := tx.Exec(`insert into user_activity (user_id, type, ts, data) values ($1, $2, $3, $4)`, userID, typ, ts, data)
	require.NoError(t, err)
}

func TestSQLRecapRepository_Waits(t *testing.T) {
	tx := getDatabaseTx()
	defer tx.Rollback()

	userID := randomInt64ID()
	otherUserID := randomInt64ID()
	stopID := randomStringID()
	otherStopID := randomStringID()
	_, err := tx.Exec(`insert into stops (id, road, description, location) values ($1, 'Test Rd', 'Test Stop', point(103.8, 1.3))`, stopID)
	require.NoError(t, err)

	base := time.Date(2026, 6, 1, 1, 0, 0, 0, time.UTC)
	stop := `{"stop_id": "` + stopID + `"}`
	// One wait of three checks, with gaps of 1 and 14 minutes ...
	insertActivity(t, tx, userID, "eta_request_message", base, stop)
	insertActivity(t, tx, userID, "eta_refresh", base.Add(1*time.Minute), stop)
	insertActivity(t, tx, userID, "eta_refresh", base.Add(15*time.Minute), stop)
	// ... then a 16 minute gap starts a new wait, and a gap of exactly 15 minutes stays within it.
	insertActivity(t, tx, userID, "eta_resend", base.Add(31*time.Minute), stop)
	insertActivity(t, tx, userID, "eta_resend", base.Add(46*time.Minute), stop)
	// A different stop at the same time is its own wait.
	insertActivity(t, tx, userID, "eta_request_message", base.Add(2*time.Minute), `{"stop_id": "`+otherStopID+`"}`)
	// Events without a stop, other users and other years are ignored.
	insertActivity(t, tx, userID, "inline_query", base, `{"query": "x"}`)
	insertActivity(t, tx, otherUserID, "eta_refresh", base, stop)
	insertActivity(t, tx, userID, "eta_refresh", time.Date(2025, 12, 31, 15, 59, 0, 0, time.UTC), stop)

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, sgt)
	waits, err := SQLRecapRepository{DB: tx}.Waits(context.Background(), userID, from, from.AddDate(1, 0, 0))
	require.NoError(t, err)

	require.Len(t, waits, 3)
	assert.Equal(t, stopID, waits[0].StopID)
	assert.Equal(t, "Test Stop", waits[0].StopDescription)
	assert.Equal(t, "Test Rd", waits[0].RoadName)
	assert.Equal(t, 3, waits[0].Events)
	assert.True(t, base.Equal(waits[0].Start))
	assert.True(t, base.Add(15*time.Minute).Equal(waits[0].End))
	assert.Equal(t, otherStopID, waits[1].StopID)
	assert.Equal(t, "", waits[1].StopDescription, "unknown stops still appear")
	assert.Equal(t, 1, waits[1].Events)
	assert.Equal(t, 2, waits[2].Events)
	assert.True(t, base.Add(31*time.Minute).Equal(waits[2].Start))
}

func TestRank_String(t *testing.T) {
	assert.Equal(t, "", Rank(0).String())
	assert.Equal(t, "top 1% of all users", Rank(1).String())
	assert.Equal(t, "top 34% of all users", Rank(34).String())
}

func TestTopPercent(t *testing.T) {
	values := []int{1, 2, 2, 5, 10}
	assert.Equal(t, Rank(90), topPercent(values, 1), "100% - (0 below + half of 1 equal) / 5")
	assert.Equal(t, Rank(60), topPercent(values, 2), "100% - (1 below + half of 2 equal) / 5")
	assert.Equal(t, Rank(30), topPercent(values, 5))
	assert.Equal(t, Rank(10), topPercent(values, 10))
	assert.Equal(t, Rank(0), topPercent(nil, 3))
	assert.Equal(t, Rank(25), topPercent([]int{1, 2, 3, 4, 5, 6}, 5), "4.5 of 6 are below, so 25% are above")

	var many []int
	for i := 1; i <= 500; i++ {
		many = append(many, i)
	}
	assert.Equal(t, Rank(99), topPercent(many, 1), "never in the top 100%")
	assert.Equal(t, Rank(1), topPercent(many, 500), "never in the top 0%")
}

func TestRecap_WithRanks(t *testing.T) {
	r := ComputeRecap([]Wait{
		{StopID: "A", Start: sgtTime(1, 5, 8, 0), End: sgtTime(1, 5, 8, 0), Events: 1},
		{StopID: "B", Start: sgtTime(1, 6, 8, 0), End: sgtTime(1, 6, 8, 0), Events: 1},
	}, 2026) // 2 waits, 2 days, 2 stops, 0 refreshes per wait
	got := r.WithRanks(Distribution{
		Waits:      []int{1, 2, 3, 4},
		ActiveDays: []int{2, 2, 2, 2},
		Stops:      []int{1, 1, 1, 2},
		Refreshes:  []float64{0, 0.5, 1.5, 2},
		Everyone:   Totals{Waits: 10, DistinctStops: 3, Refreshes: 4},
	})
	assert.Equal(t, Totals{Waits: 10, DistinctStops: 3, Refreshes: 4}, got.Everyone)
	assert.Equal(t, Ranks{Waits: 63, ActiveDays: 50, DistinctStops: 13, Refreshes: 88}, got.Ranks)
	require.NotNil(t, got.Histograms.Refreshes)
	assert.Equal(t, 0, got.Histograms.Refreshes.You)
	require.NotNil(t, got.Histograms.Waits)
	assert.Equal(t, 1, got.Histograms.Waits.You)
	assert.Nil(t, got.Histograms.ActiveDays, "everyone used it on the same number of days")
	assert.Equal(t, Histograms{}, r.Histograms, "the original is unchanged")
	assert.Equal(t, Ranks{}, r.Ranks, "the original is unchanged")
	empty := ComputeRecap(nil, 2026).WithRanks(Distribution{Waits: []int{1}, Everyone: Totals{Waits: 1}})
	assert.Equal(t, Ranks{}, empty.Ranks)
	assert.Equal(t, Totals{Waits: 1}, empty.Everyone, "a recap with no waits still gets everyone's totals")
}

func TestSQLRecapRepository_Distribution(t *testing.T) {
	tx := getDatabaseTx()
	defer tx.Rollback()

	// Use a year with no real data, so only these users are counted.
	base := time.Date(2031, 6, 1, 1, 0, 0, 0, time.UTC)
	stop := func(id string) string { return `{"stop_id": "` + id + `"}` }
	a, b := randomInt64ID(), randomInt64ID()
	// a: two waits at stop X on the same day, plus one at stop Y the next day. 3 waits, 2 days, 2 stops.
	insertActivity(t, tx, a, "eta_refresh", base, stop("X"))
	insertActivity(t, tx, a, "eta_refresh", base.Add(5*time.Minute), stop("X"))
	insertActivity(t, tx, a, "eta_refresh", base.Add(2*time.Hour), stop("X"))
	insertActivity(t, tx, a, "eta_refresh", base.Add(24*time.Hour), stop("Y"))
	insertActivity(t, tx, a, "inline_query", base, `{"query": "x"}`)
	// b: one wait.
	insertActivity(t, tx, b, "eta_refresh", base, stop("X"))
	// 16:30 UTC is 00:30 SGT the next day, so this one is on a different SGT day than the 01:00 UTC wait.
	insertActivity(t, tx, b, "eta_refresh", base.Add(15*time.Hour+30*time.Minute), stop("X"))

	from := time.Date(2031, 1, 1, 0, 0, 0, 0, sgt)
	d, err := SQLRecapRepository{DB: tx}.Distribution(context.Background(), from, from.AddDate(1, 0, 0))
	require.NoError(t, err)

	assert.ElementsMatch(t, []int{3, 2}, d.Waits)
	assert.ElementsMatch(t, []int{2, 2}, d.ActiveDays)
	assert.ElementsMatch(t, []int{2, 1}, d.Stops)
	// a: 4 checks over 3 waits; b: 2 checks over 2 waits.
	assert.ElementsMatch(t, []float64{1.0 / 3, 0}, d.Refreshes)
	assert.Equal(t, Totals{Waits: 5, DistinctStops: 2, Refreshes: 1}, d.Everyone)
}

func TestNewHistogram(t *testing.T) {
	h := newHistogram([]float64{0, 1, 1, 2, 4}, 2, 4)
	require.NotNil(t, h)
	assert.Equal(t, "0.0", h.MinLabel)
	assert.Equal(t, "4.0", h.MaxLabel)
	var counts []int
	for _, b := range h.Bins {
		counts = append(counts, b.Count)
	}
	assert.Equal(t, []int{1, 2, 1, 1}, counts, "the maximum falls in the last bin")
	assert.Equal(t, 2, h.You)
	assert.Equal(t, 2, h.MaxCount())
	assert.Equal(t, 62.5, h.YouPercent())
	assert.Equal(t, HistogramBin{Label: "3.0–4.0", Count: 1}, h.Bins[3])

	assert.Nil(t, newHistogram(nil, 0, 4))
	assert.Nil(t, newHistogram([]float64{1, 1}, 1, 4), "nothing to show when everyone is the same")
}

func TestNewIntHistogram(t *testing.T) {
	// 1 to 10 in at most 4 bins needs 3 numbers per bin: 1-3, 4-6, 7-9, 10.
	h := newIntHistogram([]int{1, 2, 3, 3, 5, 9, 10}, 5, 4)
	require.NotNil(t, h)
	assert.Equal(t, "1", h.MinLabel)
	assert.Equal(t, "10", h.MaxLabel)
	assert.Equal(t, []HistogramBin{{"1–3", 4}, {"4–6", 1}, {"7–9", 1}, {"10", 1}}, h.Bins)
	assert.Equal(t, 1, h.You)

	// A small range gets one bin per number.
	h = newIntHistogram([]int{1, 2, 3}, 3, 20)
	require.NotNil(t, h)
	assert.Equal(t, []HistogramBin{{"1", 1}, {"2", 1}, {"3", 1}}, h.Bins)
	assert.Equal(t, 2, h.You)

	assert.Nil(t, newIntHistogram(nil, 0, 4))
	assert.Nil(t, newIntHistogram([]int{2, 2}, 2, 4))
}

func TestSQLRecapRepository_ActiveDays(t *testing.T) {
	tx := getDatabaseTx()
	defer tx.Rollback()
	r := SQLRecapRepository{DB: tx}
	userID := randomInt64ID()
	stopID := randomStringID()
	stop := `{"stop_id": "` + stopID + `"}`

	// Two checks on one SGT day, one on another, and one 31 Dec UTC that is already 1 Jan in SGT.
	insertActivity(t, tx, userID, "eta_refresh", time.Date(2026, 3, 1, 1, 0, 0, 0, time.UTC), stop)
	insertActivity(t, tx, userID, "eta_refresh", time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC), stop)
	insertActivity(t, tx, userID, "eta_refresh", time.Date(2026, 3, 2, 1, 0, 0, 0, time.UTC), stop)
	insertActivity(t, tx, userID, "eta_refresh", time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC), stop)
	insertActivity(t, tx, userID, "recap_viewed", time.Date(2026, 3, 5, 1, 0, 0, 0, time.UTC), `{"year": 2026, "source": "direct"}`)
	insertActivity(t, tx, randomInt64ID(), "eta_refresh", time.Date(2026, 3, 3, 1, 0, 0, 0, time.UTC), stop)

	days, err := r.ActiveDays(context.Background(), userID, 2026)
	require.NoError(t, err)
	assert.Equal(t, 2, days)
	days, err = r.ActiveDays(context.Background(), userID, 2027)
	require.NoError(t, err)
	assert.Equal(t, 1, days)
}

func TestSQLRecapRepository_BlastCandidates(t *testing.T) {
	tx := getDatabaseTx()
	defer tx.Rollback()
	r := SQLRecapRepository{DB: tx}
	stop := `{"stop_id": "` + randomStringID() + `"}`
	notice := "recap-test-" + randomStringID()
	since := time.Date(2026, 10, 1, 0, 0, 0, 0, sgt)

	// activeDays inserts one check on each of n consecutive days ending on end.
	activeDays := func(n int, end time.Time) int64 {
		userID := randomInt64ID()
		for i := 0; i < n; i++ {
			insertActivity(t, tx, userID, "eta_refresh", end.AddDate(0, 0, -i), stop)
		}
		return userID
	}
	regular := activeDays(3, time.Date(2026, 11, 10, 9, 0, 0, 0, sgt))
	lapsed := activeDays(3, time.Date(2026, 6, 10, 9, 0, 0, 0, sgt))
	occasional := activeDays(2, time.Date(2026, 11, 10, 9, 0, 0, 0, sgt))
	alreadyTold := activeDays(3, time.Date(2026, 11, 10, 9, 0, 0, 0, sgt))
	_, err := tx.Exec(`insert into user_notices (user_id, notice, via) values ($1, $2, 'nudge')`, alreadyTold, notice)
	require.NoError(t, err)

	ids, err := r.BlastCandidates(context.Background(), 2026, 3, since, notice)
	require.NoError(t, err)
	assert.Contains(t, ids, regular)
	assert.NotContains(t, ids, lapsed, "no recent use")
	assert.NotContains(t, ids, occasional, "too few days")
	assert.NotContains(t, ids, alreadyTold)
}
