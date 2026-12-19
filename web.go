package bete

import (
	"embed"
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

// RecapWeb serves each user their own yearly recap. Who the user is comes only from
// the session cookie, which is issued by whichever LoginMethod is configured.
type RecapWeb struct {
	Sessions Sessions
	Login    LoginMethod
	Recaps   RecapRepository
	// Year is the year the recap covers, in SGT.
	Year int
}

func (h RecapWeb) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /recap", h.handlePage("recap"))
	mux.HandleFunc("GET /recap/summary", h.handlePage("summary"))
	mux.HandleFunc("POST /recap/login", h.handleLogin)
	mux.HandleFunc("POST /recap/logout", h.handleLogout)
}

type loginPageData struct {
	Form  template.HTML
	Error string
}

// handlePage serves the signed-in user's recap with the named template: "recap" plays the story
// cards, and "summary" shows every stat in one page.
func (h RecapWeb) handlePage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { h.handleRecap(w, r, name) }
}

func (h RecapWeb) handleRecap(w http.ResponseWriter, r *http.Request, name string) {
	w.Header().Set("Cache-Control", "no-store")
	userID, ok := h.Sessions.UserID(r)
	if !ok {
		h.renderLogin(w, r, http.StatusOK, "")
		return
	}
	from := time.Date(h.Year, time.January, 1, 0, 0, 0, 0, sgt)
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
	recap := ComputeRecap(waits, h.Year).WithRanks(dist)
	h.render(w, http.StatusOK, name, recap)
}

func (h RecapWeb) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r) {
		http.Error(w, "Cross-origin request refused.", http.StatusForbidden)
		return
	}
	userID, err := h.Login.Authenticate(r)
	if err != nil {
		log.Printf("recap login failed: %v", err)
		h.renderLogin(w, r, http.StatusUnauthorized, "Login failed. Please try again.")
		return
	}
	h.Sessions.Issue(w, userID)
	http.Redirect(w, r, "/recap", http.StatusSeeOther)
}

func (h RecapWeb) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "Cross-origin request refused.", http.StatusForbidden)
		return
	}
	h.Sessions.Clear(w)
	http.Redirect(w, r, "/recap", http.StatusSeeOther)
}

func (h RecapWeb) renderLogin(w http.ResponseWriter, r *http.Request, status int, msg string) {
	form, err := h.Login.LoginForm(r)
	if err != nil {
		log.Printf("error building login form: %+v", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	h.render(w, status, "login", loginPageData{Form: form, Error: msg})
}

func (h RecapWeb) render(w http.ResponseWriter, status int, name string, data interface{}) {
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
