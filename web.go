package bete

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

//go:embed web/*.html
var webFS embed.FS

var webTemplates = template.Must(template.New("web").Funcs(template.FuncMap{"percent": percent, "thousands": thousands}).ParseFS(webFS, "web/*.html"))

// percent is n as a whole percentage of max, or 0 if max isn't positive.
func percent(n, max int) int {
	if max <= 0 {
		return 0
	}
	return n * 100 / max
}

// thousands formats n with commas between groups of three digits, like 12,345.
func thousands(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + thousands(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Duration is how long the wait lasted, from its first to its last check.
func (w Wait) Duration() time.Duration {
	return w.End.Sub(w.Start).Round(time.Second)
}

// Refreshes is how many times the user checked the stop again after the first check.
func (w Wait) Refreshes() int {
	return w.Events - 1
}

// Web serves the home page, each user's own yearly recap, and their data to download or delete. Who the user is
// comes only from the session cookie, which is issued by whichever LoginMethod is configured.
type Web struct {
	Sessions Sessions
	Login    LoginMethod
	Recaps   RecapRepository
	Data     UserDataRepository
	// Clock decides which year's recap is in season.
	Clock Clock
	// Activity records views of the recap. It is optional.
	Activity ActivityRecorder
}

// ActivityRecorder records what users do.
type ActivityRecorder interface {
	Record(ctx context.Context, userID int64, activity Activity) error
}

func (h Web) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", h.handleHome)
	mux.HandleFunc("GET /privacy", h.handlePrivacy)
	mux.HandleFunc("GET /mydata", h.handleExport)
	mux.HandleFunc("POST /mydata/delete", h.handleDelete)
	mux.HandleFunc("GET /recap", h.handlePage("recap"))
	mux.HandleFunc("GET /recap/summary", h.handlePage("summary"))
	mux.HandleFunc("POST /recap/events", h.handleEvent)
	mux.HandleFunc("POST /recap/login", h.handleLogin)
	mux.HandleFunc("POST /recap/logout", h.handleLogout)
}

type loginPageData struct {
	Form  template.HTML
	Error string
}

// handlePage serves the signed-in user's recap with the named template: "recap" plays the story
// cards, and "summary" shows every stat in one page.
func (h Web) handlePage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { h.handleRecap(w, r, name) }
}

func (h Web) handleRecap(w http.ResponseWriter, r *http.Request, name string) {
	w.Header().Set("Cache-Control", "no-store")
	src := recapSource(r.URL.Query().Get("src"))
	userID, ok := h.Sessions.UserID(r)
	if !ok {
		if src != recapSourceDirect {
			// Remember where the visitor came from until they have logged in.
			http.SetCookie(w, h.sourceCookie(src, time.Hour))
		}
		h.renderLogin(w, r, http.StatusOK, "")
		return
	}
	year := RecapYear(h.Clock.Now())
	if !(name == "summary" && fromStory(r)) {
		h.recordActivity(r.Context(), userID, RecapViewedActivity{Year: year, Source: src})
	}
	from := time.Date(year, time.January, 1, 0, 0, 0, 0, sgt)
	waits, err := h.Recaps.Waits(r.Context(), userID, from, from.AddDate(1, 0, 0))
	if err != nil {
		log.Printf("error getting waits for recap: %+v", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	dist, err := h.Recaps.Distribution(r.Context(), from, from.AddDate(1, 0, 0))
	if err != nil {
		log.Printf("error getting distribution for recap: %+v", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	recap := ComputeRecap(waits, year).WithRanks(dist)
	h.render(w, http.StatusOK, name, recap)
}

func (h Web) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r) {
		http.Error(w, "Cross-origin request refused.", http.StatusForbidden)
		return
	}
	userID, err := h.Login.Authenticate(r)
	if err != nil {
		log.Printf("login failed: %v", err)
		h.renderLogin(w, r, http.StatusUnauthorized, "Login failed. Please try again.")
		return
	}
	h.Sessions.Issue(w, userID)
	target := returnPath(r)
	if c, err := r.Cookie(recapSourceCookieName); err == nil {
		// Only the recap pages record where their visitors came from.
		if src := recapSource(c.Value); src != recapSourceDirect && target != "/" {
			target += "?src=" + src
		}
		http.SetCookie(w, h.sourceCookie("", -time.Second))
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// handleEvent records how far a user got through the story cards.
func (h Web) handleEvent(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "Cross-origin request refused.", http.StatusForbidden)
		return
	}
	userID, ok := h.Sessions.UserID(r)
	if !ok {
		http.Error(w, "Not logged in.", http.StatusUnauthorized)
		return
	}
	event := r.PostFormValue("event")
	card, err := strconv.Atoi(r.PostFormValue("card"))
	if !storyEvents[event] || err != nil || card < 0 || card > maxStoryCards {
		http.Error(w, "Bad event.", http.StatusBadRequest)
		return
	}
	h.recordActivity(r.Context(), userID, RecapStoryActivity{Year: RecapYear(h.Clock.Now()), Event: event, Card: card})
	w.WriteHeader(http.StatusNoContent)
}

func (h Web) recordActivity(ctx context.Context, userID int64, activity Activity) {
	if h.Activity == nil {
		return
	}
	if err := h.Activity.Record(ctx, userID, activity); err != nil {
		log.Printf("error recording %s: %+v", activity.name(), err)
	}
}

const (
	recapSourceCookieName = "bete_recap_src"
	recapSourceDirect     = "direct"
	// maxStoryCards bounds the card index accepted from the browser.
	maxStoryCards = 20
)

// storyEvents are the ways a run through the story cards can end or restart.
var storyEvents = map[string]bool{"completed": true, "skipped": true, "replayed": true}

// recapSource is where a visit to the recap came from: the channel of the
// message that linked to it, or direct.
func recapSource(s string) string {
	switch s {
	case "blast", "nudge":
		return s
	}
	return recapSourceDirect
}

// sourceCookie holds a visitor's source across the login. A negative maxAge clears it.
func (h Web) sourceCookie(src string, maxAge time.Duration) *http.Cookie {
	return &http.Cookie{
		Name:     recapSourceCookieName,
		Value:    src,
		Path:     "/recap",
		MaxAge:   int(maxAge / time.Second),
		HttpOnly: true,
		Secure:   h.Sessions.Secure,
		SameSite: http.SameSiteLaxMode,
	}
}

func (h Web) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "Cross-origin request refused.", http.StatusForbidden)
		return
	}
	h.Sessions.Clear(w)
	http.Redirect(w, r, returnPath(r), http.StatusSeeOther)
}

// fromStory is whether r was sent by the story cards, which open the summary when they close. That view of the
// recap was recorded when the story loaded, so the summary doesn't record it again.
func fromStory(r *http.Request) bool {
	ref, err := url.Parse(r.Referer())
	return err == nil && ref.Host == r.Host && ref.Path == "/recap"
}

// isReturnPath says whether path is a page that logging in or out may go back to. Only these, so a forged "return"
// field can't send the user to another site.
func isReturnPath(path string) bool {
	switch path {
	case "/", "/recap", "/recap/summary":
		return true
	}
	return false
}

// returnPath is the page to go back to after logging in or out: the form's "return" field, else the page the
// Referer says the form was on (for pages rendered before forms had the field), else the recap. Login forms are
// shared, so this is how the home page's login lands back on the home page.
func returnPath(r *http.Request) string {
	if p := r.PostFormValue("return"); isReturnPath(p) {
		return p
	}
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host == r.Host && isReturnPath(ref.Path) {
		return ref.Path
	}
	return "/recap"
}

// loginReturnPath is the "return" value for a login form shown in response to r: the page being shown, or when a
// failed login re-renders the form, the page the failed attempt was going back to.
func loginReturnPath(r *http.Request) string {
	if isReturnPath(r.URL.Path) {
		return r.URL.Path
	}
	if r.Method == http.MethodPost {
		return returnPath(r)
	}
	return "/recap"
}

type homePageData struct {
	UserID    int64
	RecapYear int
	Form      template.HTML
	Error     string
}

func (h Web) handleHome(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	data := homePageData{RecapYear: RecapYear(h.Clock.Now())}
	if userID, ok := h.Sessions.UserID(r); ok {
		data.UserID = userID
	} else {
		form, err := h.Login.LoginForm(r)
		if err != nil {
			log.Printf("error building login form: %+v", err)
			http.Error(w, "Something went wrong.", http.StatusInternalServerError)
			return
		}
		data.Form = form
	}
	h.render(w, http.StatusOK, "home", data)
}

// handlePrivacy shows the same privacy policy that the bot's /privacy command sends.
func (h Web) handlePrivacy(w http.ResponseWriter, r *http.Request) {
	h.render(w, http.StatusOK, "privacy", template.HTML(stringPrivacyMessage))
}

// handleExport sends the signed-in user everything stored about them as a JSON file.
func (h Web) handleExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, ok := h.Sessions.UserID(r)
	if !ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	export, err := h.Data.Export(r.Context(), userID)
	if err != nil {
		log.Printf("error exporting user data: %+v", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	body, err := json.MarshalIndent(export, "", "  ")
	if err != nil {
		log.Printf("error encoding user data: %+v", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	log.Printf("user %d exported their data", userID)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="bus-eta-bot-data-%d.json"`, userID))
	w.Write(body)
}

// handleDelete deletes everything stored about the signed-in user and logs them out.
func (h Web) handleDelete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r) {
		http.Error(w, "Cross-origin request refused.", http.StatusForbidden)
		return
	}
	userID, ok := h.Sessions.UserID(r)
	if !ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		h.render(w, http.StatusBadRequest, "home", homePageData{
			UserID:    userID,
			RecapYear: RecapYear(h.Clock.Now()),
			Error:     "Tick the box to confirm you want to delete your data.",
		})
		return
	}
	deleted, err := h.Data.Delete(r.Context(), userID)
	if err != nil {
		log.Printf("error deleting user data: %+v", err)
		http.Error(w, "Something went wrong. Your data was not deleted.", http.StatusInternalServerError)
		return
	}
	log.Printf("user %d deleted their data: %d favourites, %d activity records", userID, deleted.Favourites, deleted.Activity)
	h.Sessions.Clear(w)
	h.render(w, http.StatusOK, "deleted", deleted)
}

func (h Web) renderLogin(w http.ResponseWriter, r *http.Request, status int, msg string) {
	form, err := h.Login.LoginForm(r)
	if err != nil {
		log.Printf("error building login form: %+v", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	h.render(w, status, "login", loginPageData{Form: form, Error: msg})
}

func (h Web) render(w http.ResponseWriter, status int, name string, data interface{}) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := webTemplates.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("error rendering %s: %v", name, err)
	}
}

// sameOrigin is a CSRF check for state-changing requests: browsers say where a
// request came from, and anything not from our own site is refused. Requests
// with neither header (e.g. curl) are allowed since they can't carry a victim's cookie.
func sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "":
	default:
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}
