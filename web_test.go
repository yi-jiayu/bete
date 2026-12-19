package bete

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeLogin struct {
	id      int64
	authErr error
	formErr error
}

func (f fakeLogin) LoginForm(*http.Request) (template.HTML, error) {
	return `<form id="fake-login"></form>`, f.formErr
}

func (f fakeLogin) Authenticate(*http.Request) (int64, error) { return f.id, f.authErr }

type fakeRecaps struct {
	waits   []Wait
	dist    Distribution
	err     error
	distErr error
	asked   []int64
	from    time.Time
	to      time.Time
}

func (f *fakeRecaps) Waits(_ context.Context, userID int64, from, to time.Time) ([]Wait, error) {
	f.asked = append(f.asked, userID)
	f.from, f.to = from, to
	return f.waits, f.err
}

func (f *fakeRecaps) Distribution(context.Context, time.Time, time.Time) (Distribution, error) {
	return f.dist, f.distErr
}

type recordedActivity struct {
	userID   int64
	activity Activity
}

type fakeActivity struct{ recorded []recordedActivity }

func (f *fakeActivity) Record(_ context.Context, userID int64, activity Activity) error {
	f.recorded = append(f.recorded, recordedActivity{userID, activity})
	return nil
}

func newTestWeb(login fakeLogin, recaps *fakeRecaps) (Web, *http.ServeMux) {
	clock := &fixedClock{t: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	activity := &fakeActivity{}
	h := Web{Sessions: NewSessions("token", false, clock), Login: login, Recaps: recaps, Clock: clock, Activity: activity}
	mux := http.NewServeMux()
	h.Register(mux)
	return h, mux
}

func loggedIn(h Web, userID int64, r *http.Request) *http.Request {
	w := httptest.NewRecorder()
	h.Sessions.Issue(w, userID)
	r.AddCookie(w.Result().Cookies()[0])
	return r
}

func TestWeb_NotLoggedIn(t *testing.T) {
	recaps := &fakeRecaps{}
	_, mux := newTestWeb(fakeLogin{}, recaps)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/recap", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `<form id="fake-login">`)
	assert.Empty(t, recaps.asked, "no data is fetched without a session")
}

func TestWeb_LoginFormError(t *testing.T) {
	_, mux := newTestWeb(fakeLogin{formErr: errors.New("boom")}, &fakeRecaps{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/recap", nil))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestWeb_Login(t *testing.T) {
	post := func(login fakeLogin, header map[string]string) *httptest.ResponseRecorder {
		_, mux := newTestWeb(login, &fakeRecaps{})
		r := httptest.NewRequest("POST", "/recap/login", strings.NewReader(url.Values{}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, v := range header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	t.Run("success", func(t *testing.T) {
		w := post(fakeLogin{id: 42}, nil)
		assert.Equal(t, http.StatusSeeOther, w.Code)
		assert.Equal(t, "/recap", w.Header().Get("Location"))
		require.Len(t, w.Result().Cookies(), 1)
		assert.Equal(t, sessionCookieName, w.Result().Cookies()[0].Name)
	})
	t.Run("failure", func(t *testing.T) {
		w := post(fakeLogin{authErr: errors.New("nope")}, nil)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Empty(t, w.Result().Cookies())
		assert.Contains(t, w.Body.String(), "Login failed")
		assert.Contains(t, w.Body.String(), `<form id="fake-login">`)
	})
	t.Run("cross-site is refused", func(t *testing.T) {
		w := post(fakeLogin{id: 42}, map[string]string{"Sec-Fetch-Site": "cross-site"})
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Empty(t, w.Result().Cookies())
	})
	t.Run("foreign origin is refused", func(t *testing.T) {
		w := post(fakeLogin{id: 42}, map[string]string{"Origin": "https://evil.example"})
		assert.Equal(t, http.StatusForbidden, w.Code)
	})
	t.Run("same origin is allowed", func(t *testing.T) {
		w := post(fakeLogin{id: 42}, map[string]string{"Origin": "http://example.com"})
		assert.Equal(t, http.StatusSeeOther, w.Code)
	})
}

func TestWeb_ShowsOnlyTheSessionsUser(t *testing.T) {
	recaps := &fakeRecaps{dist: Distribution{Waits: []int{0, 1, 2}, ActiveDays: []int{0, 1, 2}, Stops: []int{0, 1, 2}, Everyone: Totals{Waits: 12345}}, waits: []Wait{
		{StopID: "83129", StopDescription: "Aft Ji Xiang Ct", RoadName: "Telok Kurau Rd", Start: sgtTime(5, 26, 9, 0), End: sgtTime(5, 26, 9, 4), Events: 3},
	}}
	h, mux := newTestWeb(fakeLogin{}, recaps)

	// The query string must not choose whose recap is shown.
	r := loggedIn(h, 100710735, httptest.NewRequest("GET", "/recap?user_id=999&id=999", nil))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []int64{100710735}, recaps.asked)
	assert.Equal(t, time.Date(2026, 1, 1, 0, 0, 0, 0, sgt), recaps.from)
	assert.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, sgt), recaps.to)
	body := w.Body.String()
	// /recap plays the story cards, each with an id for linking to it.
	assert.Contains(t, body, "Aft Ji Xiang Ct")
	assert.Contains(t, body, `"name":"Aft Ji Xiang Ct"`, "the story's heatmap needs the chart data")
	assert.Contains(t, body, "Your 2026 on Bus Eta Bot")
	assert.Contains(t, body, "top 50% of all users")
	assert.Contains(t, body, `id="story"`)
	assert.Contains(t, body, `id="top-stop"`)
	assert.Contains(t, body, "Your most frequented stop")
	assert.Contains(t, body, `style="width: 100%"`, "the top stop's bar is full width")
	assert.Contains(t, body, "you refreshed 2 times!")
	assert.Contains(t, body, "Here's how it went for everyone else")
	assert.Contains(t, body, `data-digits="12,345"`)
	assert.Contains(t, body, "See all your stats")
	assert.Contains(t, body, `href="/recap/summary"`)
	assert.NotContains(t, body, `class="stats"`, "the summary is on its own page")
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))

	// /recap/summary shows every stat in one page, without the story.
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, loggedIn(h, 100710735, httptest.NewRequest("GET", "/recap/summary?user_id=999", nil)))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []int64{100710735, 100710735}, recaps.asked)
	body = w.Body.String()
	assert.Contains(t, body, `class="stats"`)
	assert.Contains(t, body, `data-slice="0"`)
	assert.Contains(t, body, `"days":[`)
	assert.Contains(t, body, `action="/recap"`, "the replay button")
	assert.NotContains(t, body, `id="story"`)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
}

func TestWeb_EmptyRecap(t *testing.T) {
	h, mux := newTestWeb(fakeLogin{}, &fakeRecaps{dist: Distribution{Everyone: Totals{Waits: 1000, DistinctStops: 20, Refreshes: 1}}})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, loggedIn(h, 7, httptest.NewRequest("GET", "/recap", nil)))
	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	// The story still shows the user's zeroes, then how everyone else did.
	assert.Contains(t, body, `id="story"`)
	assert.Contains(t, body, `data-digits="0"`)
	assert.NotContains(t, body, "Your most frequented stop")
	assert.NotContains(t, body, "On average you refreshed")
	assert.Contains(t, body, "Here's how it went for everyone else")
	assert.Contains(t, body, `data-digits="1,000"`)
	assert.Contains(t, body, "<p>time</p>", "everyone refreshed once")
	assert.NotContains(t, body, "See all your stats")

	w = httptest.NewRecorder()
	mux.ServeHTTP(w, loggedIn(h, 7, httptest.NewRequest("GET", "/recap/summary", nil)))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "No bus waits recorded for 2026")
	assert.NotContains(t, w.Body.String(), `class="stats"`)
}

func TestThousands(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 46685: "46,685", 1234567: "1,234,567", -1234: "-1,234"} {
		assert.Equal(t, want, thousands(n))
	}
}

func TestWeb_RepositoryError(t *testing.T) {
	h, mux := newTestWeb(fakeLogin{}, &fakeRecaps{err: errors.New("boom")})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, loggedIn(h, 7, httptest.NewRequest("GET", "/recap", nil)))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestWeb_DistributionError(t *testing.T) {
	h, mux := newTestWeb(fakeLogin{}, &fakeRecaps{
		waits:   []Wait{{StopID: "1", Start: sgtTime(5, 1, 8, 0), End: sgtTime(5, 1, 8, 0), Events: 1}},
		distErr: errors.New("boom"),
	})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, loggedIn(h, 7, httptest.NewRequest("GET", "/recap", nil)))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestWeb_Logout(t *testing.T) {
	_, mux := newTestWeb(fakeLogin{}, &fakeRecaps{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/recap/logout", nil))
	assert.Equal(t, http.StatusSeeOther, w.Code)
	require.Len(t, w.Result().Cookies(), 1)
	assert.Equal(t, -1, w.Result().Cookies()[0].MaxAge)
}

type fakeUserData struct {
	export  UserDataExport
	deleted DeletedUserData
	err     error
	exports []int64
	deletes []int64
}

func (f *fakeUserData) Export(_ context.Context, userID int64) (UserDataExport, error) {
	f.exports = append(f.exports, userID)
	e := f.export
	e.UserID = userID
	return e, f.err
}

func (f *fakeUserData) Delete(_ context.Context, userID int64) (DeletedUserData, error) {
	f.deletes = append(f.deletes, userID)
	return f.deleted, f.err
}

func newTestWebWithData(data *fakeUserData) (Web, *http.ServeMux) {
	h, _ := newTestWeb(fakeLogin{}, &fakeRecaps{})
	h.Data = data
	mux := http.NewServeMux()
	h.Register(mux)
	return h, mux
}

func deleteRequest(form url.Values) *http.Request {
	r := httptest.NewRequest("POST", "/mydata/delete", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestWeb_Home(t *testing.T) {
	h, mux := newTestWebWithData(&fakeUserData{})

	t.Run("logged out shows the login form", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `<form id="fake-login">`)
		assert.NotContains(t, w.Body.String(), "Delete my data")
	})
	t.Run("logged in shows data links", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, loggedIn(h, 42, httptest.NewRequest("GET", "/", nil)))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `href="/mydata"`)
		assert.Contains(t, w.Body.String(), "Delete my data")
		assert.NotContains(t, w.Body.String(), `<form id="fake-login">`)
	})
	t.Run("other paths are not the home page", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/nope", nil))
		assert.Equal(t, http.StatusNotFound, w.Code)
	})
}

func TestWeb_Privacy(t *testing.T) {
	_, mux := newTestWebWithData(&fakeUserData{})

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/privacy", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), stringPrivacyMessage, "the page shows the bot's policy unescaped")

	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	assert.Contains(t, w.Body.String(), `href="/privacy"`, "the home page links to it")
}

func TestWeb_LoginReturnsToFormsReturnField(t *testing.T) {
	_, mux := newTestWeb(fakeLogin{id: 42}, &fakeRecaps{})
	post := func(path, ret, referer string) string {
		r := httptest.NewRequest("POST", path, strings.NewReader(url.Values{"return": {ret}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Header().Get("Location")
	}
	for _, path := range []string{"/recap/login", "/recap/logout"} {
		t.Run(path, func(t *testing.T) {
			assert.Equal(t, "/", post(path, "/", ""), "without a Referer")
			assert.Equal(t, "/recap/summary", post(path, "/recap/summary", "http://example.com/"), "over the Referer")
			for _, ret := range []string{"https://evil.example/", "//evil.example/", "/mydata", ""} {
				assert.Equal(t, "/recap", post(path, ret, ""), "refuses %q", ret)
			}
		})
	}
}

func TestLoginReturnPath(t *testing.T) {
	assert.Equal(t, "/", loginReturnPath(httptest.NewRequest("GET", "/", nil)))
	assert.Equal(t, "/recap/summary", loginReturnPath(httptest.NewRequest("GET", "/recap/summary", nil)))
	assert.Equal(t, "/recap", loginReturnPath(httptest.NewRequest("GET", "/mydata", nil)))

	failed := httptest.NewRequest("POST", "/recap/login", strings.NewReader("return=%2F"))
	failed.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	assert.Equal(t, "/", loginReturnPath(failed), "a failed login's form keeps going back to the same page")
}

func TestWeb_LoginReturnsToHomePage(t *testing.T) {
	_, mux := newTestWeb(fakeLogin{id: 42}, &fakeRecaps{})
	r := httptest.NewRequest("POST", "/recap/login", nil)
	r.Header.Set("Referer", "http://example.com/")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	assert.Equal(t, "/", w.Header().Get("Location"))

	r = httptest.NewRequest("POST", "/recap/login", nil)
	r.Header.Set("Referer", "https://evil.example/")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	assert.Equal(t, "/recap", w.Header().Get("Location"), "foreign referers fall back to the recap")
}

func TestWeb_Export(t *testing.T) {
	data := &fakeUserData{export: UserDataExport{Favourites: []ExportedFavorite{{"Home", "96049"}}, Activity: []ExportedActivity{}}}
	h, mux := newTestWebWithData(data)

	t.Run("logged out redirects home", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/mydata", nil))
		assert.Equal(t, http.StatusSeeOther, w.Code)
		assert.Equal(t, "/", w.Header().Get("Location"))
		assert.Empty(t, data.exports)
	})
	t.Run("logged in gets their own data", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, loggedIn(h, 42, httptest.NewRequest("GET", "/mydata", nil)))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, []int64{42}, data.exports)
		assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
		assert.Contains(t, w.Header().Get("Content-Disposition"), "attachment")
		assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		assert.JSONEq(t, `{"user_id": 42, "exported_at": "0001-01-01T00:00:00Z", "favourites": [{"name": "Home", "query": "96049"}], "activity": []}`, w.Body.String())
	})
}

func TestWeb_Delete(t *testing.T) {
	t.Run("deletes the session user's data and logs out", func(t *testing.T) {
		data := &fakeUserData{deleted: DeletedUserData{Favourites: 2, Activity: 1234}}
		h, mux := newTestWebWithData(data)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, loggedIn(h, 42, deleteRequest(url.Values{"confirm": {"yes"}})))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, []int64{42}, data.deletes)
		assert.Contains(t, w.Body.String(), "2 favourites")
		assert.Contains(t, w.Body.String(), "1,234 activity records")
		require.Len(t, w.Result().Cookies(), 1)
		assert.Equal(t, -1, w.Result().Cookies()[0].MaxAge)
	})
	t.Run("requires confirmation", func(t *testing.T) {
		data := &fakeUserData{}
		h, mux := newTestWebWithData(data)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, loggedIn(h, 42, deleteRequest(url.Values{})))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, data.deletes)
	})
	t.Run("requires login", func(t *testing.T) {
		data := &fakeUserData{}
		_, mux := newTestWebWithData(data)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, deleteRequest(url.Values{"confirm": {"yes"}}))
		assert.Equal(t, http.StatusSeeOther, w.Code)
		assert.Empty(t, data.deletes)
	})
	t.Run("cross-site is refused", func(t *testing.T) {
		data := &fakeUserData{}
		h, mux := newTestWebWithData(data)
		r := loggedIn(h, 42, deleteRequest(url.Values{"confirm": {"yes"}}))
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Empty(t, data.deletes)
	})
	t.Run("failure keeps the session", func(t *testing.T) {
		data := &fakeUserData{err: errors.New("boom")}
		h, mux := newTestWebWithData(data)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, loggedIn(h, 42, deleteRequest(url.Values{"confirm": {"yes"}})))
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Contains(t, w.Body.String(), "not deleted")
		assert.Empty(t, w.Result().Cookies())
	})
}

func TestWeb_ShowsTheYearInSeason(t *testing.T) {
	for _, tc := range []struct {
		now  time.Time
		year int
	}{
		{time.Date(2027, 11, 30, 12, 0, 0, 0, sgt), 2026},
		{time.Date(2027, 12, 1, 0, 0, 0, 0, sgt), 2027},
		{time.Date(2028, 1, 15, 12, 0, 0, 0, sgt), 2027},
	} {
		recaps := &fakeRecaps{}
		h, mux := newTestWeb(fakeLogin{}, recaps)
		h.Clock.(*fixedClock).t = tc.now
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, loggedIn(h, 7, httptest.NewRequest("GET", "/recap", nil)))
		assert.Equal(t, time.Date(tc.year, 1, 1, 0, 0, 0, 0, sgt), recaps.from, tc.now.String())
		assert.Contains(t, w.Body.String(), fmt.Sprintf("Your %d on Bus Eta Bot", tc.year))
	}
}

func TestWeb_RecordsViewsBySource(t *testing.T) {
	for _, tc := range []struct{ query, source string }{
		{"", "direct"},
		{"?src=blast", "blast"},
		{"?src=nudge", "nudge"},
		{"?src=anything-else", "direct"},
	} {
		h, mux := newTestWeb(fakeLogin{}, &fakeRecaps{})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, loggedIn(h, 7, httptest.NewRequest("GET", "/recap"+tc.query, nil)))
		assert.Equal(t, []recordedActivity{{7, RecapViewedActivity{Year: 2026, Source: tc.source}}}, h.Activity.(*fakeActivity).recorded, tc.query)
	}
}

func TestWeb_SummaryAfterStoryIsNotAnotherView(t *testing.T) {
	summary := func(referer string) []recordedActivity {
		h, mux := newTestWeb(fakeLogin{}, &fakeRecaps{})
		r := httptest.NewRequest("GET", "/recap/summary", nil)
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		mux.ServeHTTP(httptest.NewRecorder(), loggedIn(h, 7, r))
		return h.Activity.(*fakeActivity).recorded
	}
	assert.Empty(t, summary("http://example.com/recap?src=nudge"), "closing the story")
	view := []recordedActivity{{7, RecapViewedActivity{Year: 2026, Source: "direct"}}}
	assert.Equal(t, view, summary(""), "opened directly")
	assert.Equal(t, view, summary("http://example.com/"), "from the home page")
	assert.Equal(t, view, summary("https://elsewhere.example/recap"), "from another site")
}

func TestWeb_SourceSurvivesLogin(t *testing.T) {
	h, mux := newTestWeb(fakeLogin{id: 42}, &fakeRecaps{})

	// Opening the link while logged out remembers the source.
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/recap?src=nudge", nil))
	require.Len(t, w.Result().Cookies(), 1)
	srcCookie := w.Result().Cookies()[0]
	assert.Equal(t, recapSourceCookieName, srcCookie.Name)
	assert.Equal(t, "nudge", srcCookie.Value)
	assert.Empty(t, h.Activity.(*fakeActivity).recorded, "nothing is recorded until the user is known")

	// Logging in sends them back to the recap with the source, and forgets it.
	r := httptest.NewRequest("POST", "/recap/login", strings.NewReader(url.Values{}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(srcCookie)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	assert.Equal(t, "/recap?src=nudge", w.Header().Get("Location"))
	var cleared bool
	for _, c := range w.Result().Cookies() {
		if c.Name == recapSourceCookieName {
			cleared = c.MaxAge < 0
		}
	}
	assert.True(t, cleared)
}

func TestWeb_Events(t *testing.T) {
	post := func(h Web, mux *http.ServeMux, form url.Values, loggedInAs int64) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/recap/events", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if loggedInAs != 0 {
			r = loggedIn(h, loggedInAs, r)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	t.Run("records how far the user got", func(t *testing.T) {
		h, mux := newTestWeb(fakeLogin{}, &fakeRecaps{})
		w := post(h, mux, url.Values{"event": {"skipped"}, "card": {"3"}}, 7)
		assert.Equal(t, http.StatusNoContent, w.Code)
		assert.Equal(t, []recordedActivity{{7, RecapStoryActivity{Year: 2026, Event: "skipped", Card: 3}}}, h.Activity.(*fakeActivity).recorded)
	})
	t.Run("needs a session", func(t *testing.T) {
		h, mux := newTestWeb(fakeLogin{}, &fakeRecaps{})
		w := post(h, mux, url.Values{"event": {"skipped"}, "card": {"3"}}, 0)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Empty(t, h.Activity.(*fakeActivity).recorded)
	})
	t.Run("refuses unknown events", func(t *testing.T) {
		h, mux := newTestWeb(fakeLogin{}, &fakeRecaps{})
		w := post(h, mux, url.Values{"event": {"exploded"}, "card": {"3"}}, 7)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, h.Activity.(*fakeActivity).recorded)
	})
}
