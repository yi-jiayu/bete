package bete

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/pkg/errors"
)

// waitGap is the longest pause between two checks of the same stop that still
// counts as the same wait for a bus.
const waitGap = 15 * time.Minute

// Wait is a run of checks by one user of one stop with no gap longer than
// waitGap, i.e. one wait for a bus.
type Wait struct {
	StopID          string
	StopDescription string
	RoadName        string
	Start           time.Time
	End             time.Time
	// Events is how many times the user checked the stop during this wait.
	Events int
}

type RecapRepository interface {
	// Waits returns a user's waits starting in [from, to), ordered by start time.
	Waits(ctx context.Context, userID int64, from, to time.Time) ([]Wait, error)
	// Distribution returns how every user with a wait starting in [from, to) compares on each metric.
	Distribution(ctx context.Context, from, to time.Time) (Distribution, error)
}

type SQLRecapRepository struct {
	DB Conn
}

const waitsQuery = `
with ev as (
    select ts, data ->> 'stop_id' as stop_id
    from user_activity
    where user_id = $1
      and ts >= $2
      and ts < $3
      and data ->> 'stop_id' is not null
),
marked as (
    select ts,
           stop_id,
           case
               when lag(ts) over w is null or ts - lag(ts) over w > $4 * interval '1 second' then 1
               else 0
           end as brk
    from ev
    window w as (partition by stop_id order by ts)
),
grouped as (
    select ts, stop_id, sum(brk) over (partition by stop_id order by ts) as wait_id
    from marked
)
select g.stop_id,
       coalesce(s.description, ''),
       coalesce(s.road, ''),
       min(g.ts),
       max(g.ts),
       count(*)
from grouped g
         left join stops s on s.id = g.stop_id
group by g.stop_id, g.wait_id, s.description, s.road
order by min(g.ts), g.stop_id`

func (r SQLRecapRepository) Waits(ctx context.Context, userID int64, from, to time.Time) ([]Wait, error) {
	rows, err := r.DB.Query(waitsQuery, userID, from, to, int64(waitGap/time.Second))
	if err != nil {
		return nil, errors.Wrap(err, "error querying waits")
	}
	defer rows.Close()
	var waits []Wait
	for rows.Next() {
		var w Wait
		if err := rows.Scan(&w.StopID, &w.StopDescription, &w.RoadName, &w.Start, &w.End, &w.Events); err != nil {
			return waits, errors.Wrap(err, "error scanning wait")
		}
		waits = append(waits, w)
	}
	if err := rows.Err(); err != nil {
		return waits, errors.Wrap(err, "error iterating waits")
	}
	return waits, nil
}

const distributionQuery = `
with ev as (
    select user_id, ts, data ->> 'stop_id' as stop_id
    from user_activity
    where ts >= $1
      and ts < $2
      and data ->> 'stop_id' is not null
),
marked as (
    select user_id,
           ts,
           stop_id,
           case
               when lag(ts) over w is null or ts - lag(ts) over w > $3 * interval '1 second' then 1
               else 0
           end as brk
    from ev
    window w as (partition by user_id, stop_id order by ts)
),
grouped as (
    select user_id, ts, stop_id, sum(brk) over (partition by user_id, stop_id order by ts) as wait_id
    from marked
),
waits as (
    select user_id, stop_id, min(ts) as start_ts, count(*) as checks
    from grouped
    group by user_id, stop_id, wait_id
)
select count(*),
       count(distinct (start_ts at time zone 'Asia/Singapore')::date),
       count(distinct stop_id),
       sum(checks)
from waits
group by user_id`

// distinctStopsQuery counts the stops anyone checked in [$1, $2).
const distinctStopsQuery = `
select count(distinct data ->> 'stop_id')
from user_activity
where ts >= $1
  and ts < $2
  and data ->> 'stop_id' is not null`

func (r SQLRecapRepository) Distribution(ctx context.Context, from, to time.Time) (Distribution, error) {
	rows, err := r.DB.Query(distributionQuery, from, to, int64(waitGap/time.Second))
	if err != nil {
		return Distribution{}, errors.Wrap(err, "error querying distribution")
	}
	defer rows.Close()
	var d Distribution
	for rows.Next() {
		var waits, days, stops, checks int
		if err := rows.Scan(&waits, &days, &stops, &checks); err != nil {
			return d, errors.Wrap(err, "error scanning distribution")
		}
		d.Waits = append(d.Waits, waits)
		d.ActiveDays = append(d.ActiveDays, days)
		d.Stops = append(d.Stops, stops)
		d.Refreshes = append(d.Refreshes, avgRefreshes(checks, waits))
		d.Everyone.Waits += waits
		d.Everyone.Refreshes += checks - waits
	}
	if err := rows.Err(); err != nil {
		return d, errors.Wrap(err, "error iterating distribution")
	}
	if err := r.DB.QueryRow(distinctStopsQuery, from, to).Scan(&d.Everyone.DistinctStops); err != nil {
		return d, errors.Wrap(err, "error counting distinct stops")
	}
	return d, nil
}

// ActiveDays is how many days of the year, in SGT, the user checked a bus stop.
func (r SQLRecapRepository) ActiveDays(ctx context.Context, userID int64, year int) (int, error) {
	from := time.Date(year, time.January, 1, 0, 0, 0, 0, sgt)
	var days int
	err := r.DB.QueryRow(`
select count(distinct (ts at time zone 'Asia/Singapore')::date)
from user_activity
where user_id = $1
  and ts >= $2
  and ts < $3
  and data ->> 'stop_id' is not null`, userID, from, from.AddDate(1, 0, 0)).Scan(&days)
	if err != nil {
		return 0, errors.Wrap(err, "error counting active days")
	}
	return days, nil
}

// BlastCandidates lists the users who checked a bus stop on at least minDays
// days of the year and have done so since the given time, but have not been
// sent notice.
func (r SQLRecapRepository) BlastCandidates(ctx context.Context, year, minDays int, since time.Time, notice string) ([]int64, error) {
	from := time.Date(year, time.January, 1, 0, 0, 0, 0, sgt)
	rows, err := r.DB.Query(`
select a.user_id
from user_activity a
where a.ts >= $1
  and a.ts < $2
  and a.data ->> 'stop_id' is not null
  and not exists (select 1 from user_notices n where n.user_id = a.user_id and n.notice = $5)
group by a.user_id
having count(distinct (a.ts at time zone 'Asia/Singapore')::date) >= $3
   and max(a.ts) >= $4
order by a.user_id`, from, from.AddDate(1, 0, 0), minDays, since, notice)
	if err != nil {
		return nil, errors.Wrap(err, "error querying blast candidates")
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return ids, errors.Wrap(err, "error scanning blast candidate")
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return ids, errors.Wrap(err, "error iterating blast candidates")
	}
	return ids, nil
}

// Distribution holds one value per user, for each metric shown in a recap.
type Distribution struct {
	Waits      []int
	ActiveDays []int
	Stops      []int
	// Refreshes is each user's average number of refreshes per wait.
	Refreshes []float64
	// Everyone adds up every user's waits.
	Everyone Totals
}

// Totals adds up the waits of every user.
type Totals struct {
	Waits int
	// DistinctStops is how many different stops anyone checked.
	DistinctStops int
	// Refreshes is how many times anyone checked a stop again during a wait.
	Refreshes int
}

// avgRefreshes is the average number of checks after the first, per wait.
func avgRefreshes(checks, waits int) float64 {
	return float64(checks-waits) / float64(waits)
}

// topPercent is how far up the ranking v is, as the smallest whole percentage of values it is in the top
// of, counting half of the values equal to it as above it. v is expected to be one of the values.
func topPercent[T int | float64](values []T, v T) Rank {
	n := len(values)
	if n == 0 {
		return 0
	}
	var below, equal int
	for _, x := range values {
		switch {
		case x < v:
			below++
		case x == v:
			equal++
		}
	}
	// 100 - 100*(below + equal/2)/n, rounded up, in integer arithmetic.
	top := (100*n - 50*(2*below+equal) + n - 1) / n
	// Keep the label sensible at both ends: nobody is in the top 0% or the top 100%.
	if top < 1 {
		top = 1
	}
	if top > 99 {
		top = 99
	}
	return Rank(top)
}

// Rank is how a user compares with everyone else, as a top percentage from 1 to 99, or 0 if it isn't known.
type Rank int

// String formats the rank like "top 11% of all users", or "" if it isn't known.
func (p Rank) String() string {
	if p <= 0 {
		return ""
	}
	return fmt.Sprintf("top %d%% of all users", int(p))
}

// Ranks compares a user with everyone else with a recap.
type Ranks struct {
	Waits         Rank
	ActiveDays    Rank
	DistinctStops Rank
	Refreshes     Rank
}

// WithRanks returns the recap with its ranks and everyone's totals filled in from d. A recap with no
// waits gets only the totals.
func (r Recap) WithRanks(d Distribution) Recap {
	r.Everyone = d.Everyone
	if r.Waits == 0 {
		return r
	}
	r.Ranks = Ranks{
		Waits:         topPercent(d.Waits, r.Waits),
		ActiveDays:    topPercent(d.ActiveDays, r.ActiveDays),
		DistinctStops: topPercent(d.Stops, r.DistinctStops),
		Refreshes:     topPercent(d.Refreshes, r.AvgRefreshesPerWait),
	}
	r.Histograms = Histograms{
		Waits:         newIntHistogram(d.Waits, r.Waits, histogramBins),
		ActiveDays:    newIntHistogram(d.ActiveDays, r.ActiveDays, histogramBins),
		DistinctStops: newIntHistogram(d.Stops, r.DistinctStops, histogramBins),
		Refreshes:     newHistogram(d.Refreshes, r.AvgRefreshesPerWait, histogramBins),
	}
	return r
}

// histogramBins is the most bars a recap histogram has.
const histogramBins = 20

// Histograms show how everyone with a recap is spread out on each headline number. Each is nil if there
// is nothing to draw.
type Histograms struct {
	Waits         *Histogram
	ActiveDays    *Histogram
	DistinctStops *Histogram
	Refreshes     *Histogram
}

// Histogram counts values in equal-width bins, and marks the bin a user's own value is in.
type Histogram struct {
	// MinLabel and MaxLabel are the smallest and largest values, formatted.
	MinLabel, MaxLabel string
	Bins               []HistogramBin
	// You is the index of the bin with the user's own value.
	You int
}

// HistogramBin counts the values in a range, described by Label.
type HistogramBin struct {
	Label string
	Count int
}

// MaxCount is the count of the fullest bin.
func (h Histogram) MaxCount() int {
	var m int
	for _, b := range h.Bins {
		m = max(m, b.Count)
	}
	return m
}

// YouPercent is how far across the histogram the middle of the user's bin is, as a percentage.
func (h Histogram) YouPercent() float64 {
	return (float64(h.You) + 0.5) * 100 / float64(len(h.Bins))
}

// newHistogram returns a histogram of values in n bins from the smallest value to the largest, with v
// marked, or nil if the values are all the same. Values are labelled to one decimal place.
func newHistogram(values []float64, v float64, n int) *Histogram {
	if len(values) == 0 {
		return nil
	}
	lo, hi := slices.Min(values), slices.Max(values)
	if lo == hi {
		return nil
	}
	width := (hi - lo) / float64(n)
	bin := func(x float64) int {
		return max(0, min(n-1, int((x-lo)/width)))
	}
	h := &Histogram{MinLabel: fmt.Sprintf("%.1f", lo), MaxLabel: fmt.Sprintf("%.1f", hi), Bins: make([]HistogramBin, n), You: bin(v)}
	for i := range h.Bins {
		h.Bins[i].Label = fmt.Sprintf("%.1f–%.1f", lo+float64(i)*width, lo+float64(i+1)*width)
	}
	for _, x := range values {
		h.Bins[bin(x)].Count++
	}
	return h
}

// newIntHistogram is like newHistogram for whole numbers: every bin covers the same number of whole
// numbers, so there may be fewer than n bins.
func newIntHistogram(values []int, v int, n int) *Histogram {
	if len(values) == 0 {
		return nil
	}
	lo, hi := slices.Min(values), slices.Max(values)
	if lo == hi {
		return nil
	}
	width := (hi - lo + n) / n // ceil((hi-lo+1)/n)
	bins := (hi-lo)/width + 1
	h := &Histogram{MinLabel: strconv.Itoa(lo), MaxLabel: strconv.Itoa(hi), Bins: make([]HistogramBin, bins), You: (v - lo) / width}
	for i := range h.Bins {
		first, last := lo+i*width, min(hi, lo+(i+1)*width-1)
		if first == last {
			h.Bins[i].Label = strconv.Itoa(first)
		} else {
			h.Bins[i].Label = fmt.Sprintf("%d–%d", first, last)
		}
	}
	for _, x := range values {
		h.Bins[(x-lo)/width].Count++
	}
	return h
}

// StopCount is how often a user waited at a stop, and when.
type StopCount struct {
	StopID      string
	Description string
	RoadName    string
	Waits       int

	ByHour    [24]int
	ByWeekday [7]int // Monday first
	ByMonth   [12]int
	// ByDay has one count for each day of the year, starting from 1 January.
	ByDay []int
}

func (s *StopCount) add(w Wait) {
	start := w.Start.In(sgt)
	s.Waits++
	if d := start.YearDay() - 1; d < len(s.ByDay) {
		s.ByDay[d]++
	}
	s.ByHour[start.Hour()]++
	s.ByWeekday[(int(start.Weekday())+6)%7]++
	s.ByMonth[start.Month()-1]++
}

// Recap summarises a user's waits over a year. All dates and times are in SGT.
type Recap struct {
	Year int

	Waits  int
	Checks int
	// SingleCheckWaits is the number of waits where the user checked only once.
	SingleCheckWaits int
	// AvgRefreshesPerWait is the average number of checks after the first, across all waits.
	AvgRefreshesPerWait float64

	ActiveDays    int
	DistinctStops int
	TopStops      []StopCount
	// OtherStops adds up every stop outside TopStops. Its Waits is 0 if there are none.
	OtherStops StopCount

	// Ranks is zero unless WithRanks was called.
	Ranks Ranks
	// Everyone is zero unless WithRanks was called.
	Everyone Totals
	// Histograms is zero unless WithRanks was called.
	Histograms Histograms

	ByMonth   [12]int
	ByHour    [24]int
	ByWeekday [7]int // Monday first
	// ByDay has one count for each day of the year, starting from 1 January.
	ByDay []int

	// PeakHour is the hour of day with the most waits, or -1 if there are none.
	PeakHour        int
	BusiestDay      time.Time
	BusiestDayWaits int

	// LongestWait is the wait with the most checks, or nil if there are none.
	LongestWait *Wait

	FirstSeen time.Time
	LastSeen  time.Time
}

// MaxStopWaits is the most waits at any one of the top stops, or at all the other stops together.
func (r Recap) MaxStopWaits() int {
	max := r.OtherStops.Waits
	for _, s := range r.TopStops {
		if s.Waits > max {
			max = s.Waits
		}
	}
	return max
}

const topStopsLimit = 5

// ComputeRecap aggregates waits into a Recap. Waits are bucketed by their start time in SGT.
func ComputeRecap(waits []Wait, year int) Recap {
	r := Recap{Year: year, PeakHour: -1}
	if len(waits) == 0 {
		return r
	}

	daysInYear := time.Date(year, 12, 31, 0, 0, 0, 0, sgt).YearDay()
	r.ByDay = make([]int, daysInYear)
	stops := make(map[string]*StopCount)

	for i := range waits {
		w := waits[i]
		start := w.Start.In(sgt)

		r.Waits++
		r.Checks += w.Events
		if w.Events == 1 {
			r.SingleCheckWaits++
		}

		r.ByMonth[start.Month()-1]++
		r.ByHour[start.Hour()]++
		r.ByWeekday[(int(start.Weekday())+6)%7]++
		if d := start.YearDay() - 1; d < daysInYear {
			r.ByDay[d]++
		}

		s, ok := stops[w.StopID]
		if !ok {
			s = &StopCount{StopID: w.StopID, Description: w.StopDescription, RoadName: w.RoadName, ByDay: make([]int, daysInYear)}
			stops[w.StopID] = s
		}
		s.add(w)

		if r.LongestWait == nil || w.Events > r.LongestWait.Events {
			longest := w
			r.LongestWait = &longest
		}
		if r.FirstSeen.IsZero() || w.Start.Before(r.FirstSeen) {
			r.FirstSeen = w.Start
		}
		if w.End.After(r.LastSeen) {
			r.LastSeen = w.End
		}
	}

	r.AvgRefreshesPerWait = avgRefreshes(r.Checks, r.Waits)
	r.DistinctStops = len(stops)
	r.FirstSeen = r.FirstSeen.In(sgt)
	r.LastSeen = r.LastSeen.In(sgt)

	ranked := make([]StopCount, 0, len(stops))
	for _, s := range stops {
		ranked = append(ranked, *s)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Waits != ranked[j].Waits {
			return ranked[i].Waits > ranked[j].Waits
		}
		return ranked[i].StopID < ranked[j].StopID
	})
	if len(ranked) > topStopsLimit {
		r.TopStops = ranked[:topStopsLimit]
		r.OtherStops.Description = "Others"
		r.OtherStops.ByDay = make([]int, daysInYear)
		for _, s := range ranked[topStopsLimit:] {
			r.OtherStops.Waits += s.Waits
			for i, n := range s.ByHour {
				r.OtherStops.ByHour[i] += n
			}
			for i, n := range s.ByWeekday {
				r.OtherStops.ByWeekday[i] += n
			}
			for i, n := range s.ByMonth {
				r.OtherStops.ByMonth[i] += n
			}
			for i, n := range s.ByDay {
				r.OtherStops.ByDay[i] += n
			}
		}
	} else {
		r.TopStops = ranked
	}

	for h, n := range r.ByHour {
		if n > 0 && (r.PeakHour == -1 || n > r.ByHour[r.PeakHour]) {
			r.PeakHour = h
		}
	}

	// The earliest day wins a tie.
	for d, n := range r.ByDay {
		if n > 0 {
			r.ActiveDays++
		}
		if n > r.BusiestDayWaits {
			r.BusiestDay, r.BusiestDayWaits = time.Date(year, 1, 1+d, 0, 0, 0, 0, sgt), n
		}
	}
	return r
}

// chartStop is one stop filter's counts for each chart, as sent to the page.
type chartStop struct {
	Name     string `json:"name"`
	Other    bool   `json:"other"`
	Hours    []int  `json:"hours"`
	Weekdays []int  `json:"weekdays"`
	Months   []int  `json:"months"`
	Days     []int  `json:"days"`
}

// chartDef describes one chart's categories. Key names the chartStop field it reads.
type chartDef struct {
	Key    string   `json:"key"`
	Title  string   `json:"title"`
	Labels []string `json:"labels"`
	Names  []string `json:"names"`
}

// chartData is everything the page's script needs to draw the stacked charts.
type chartData struct {
	Year int `json:"year"`
	// Stops are the top stops followed by the other stops, if any, in the same order as the page's stop filters.
	Stops  []chartStop `json:"stops"`
	Charts []chartDef  `json:"charts"`
}

// ChartData returns the data for the charts of when a user waits, sliced by stop.
func (r Recap) ChartData() chartData {
	stops := make([]chartStop, 0, len(r.TopStops)+1)
	add := func(s StopCount, other bool) {
		name := s.Description
		if name == "" {
			name = s.StopID
		}
		stops = append(stops, chartStop{Name: name, Other: other, Hours: s.ByHour[:], Weekdays: s.ByWeekday[:], Months: s.ByMonth[:], Days: s.ByDay})
	}
	for _, s := range r.TopStops {
		add(s, false)
	}
	if r.OtherStops.Waits > 0 {
		add(r.OtherStops, true)
	}

	hours := make([]string, 24)
	hourNames := make([]string, 24)
	for i := range hours {
		hours[i] = fmt.Sprintf("%02d", i)
		hourNames[i] = hours[i] + ":00"
	}
	weekdays := []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
	months := make([]string, 12)
	monthNames := make([]string, 12)
	for i := range months {
		monthNames[i] = time.Month(i + 1).String()
		months[i] = monthNames[i][:3]
	}
	weekdayLabels := make([]string, 7)
	for i, d := range weekdays {
		weekdayLabels[i] = d[:3]
	}

	return chartData{
		Year:  r.Year,
		Stops: stops,
		Charts: []chartDef{
			{Key: "hours", Title: "By hour of day", Labels: hours, Names: hourNames},
			{Key: "weekdays", Title: "By day of week", Labels: weekdayLabels, Names: weekdays},
			{Key: "months", Title: "By month", Labels: months, Names: monthNames},
		},
	}
}
