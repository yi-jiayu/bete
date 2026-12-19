package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"

	_ "github.com/lib/pq"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/yi-jiayu/datamall/v3"
	"github.com/yi-jiayu/ted"

	"github.com/yi-jiayu/bete"
)

var (
	commit      = "master"
	environment = os.Getenv("ENVIRONMENT")
)

var (
	httpIncomingRequestDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name: "http_incoming_request_duration_seconds",
			Help: "Duration of incoming HTTP requests by path, status code and method.",
		},
		[]string{"path", "code", "method"},
	)
	httpOutgoingRequestDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name: "http_outgoing_request_duration_seconds",
			Help: "Duration of outgoing HTTP requests by service and status code.",
		},
		[]string{"service", "code"},
	)
)

func newTelegramWebhookHandler(b bete.Bete) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var update ted.Update
		err := json.NewDecoder(r.Body).Decode(&update)
		if err != nil {
			log.Printf("error decoding update: %v", err)
			return
		}
		b.HandleUpdate(r.Context(), update)
	}
}

func init() {
	if environment == "" {
		environment = "development"
	}
}

func main() {
	accountKey := os.Getenv("DATAMALL_ACCOUNT_KEY")
	if accountKey == "" {
		log.Fatal("DATAMALL_ACCOUNT_KEY environment variable not set")
	}
	dm := datamall.NewClient(accountKey, &http.Client{
		Transport: promhttp.InstrumentRoundTripperDuration(
			httpOutgoingRequestDurationSeconds.MustCurryWith(prometheus.Labels{"service": "datamall"}),
			http.DefaultTransport,
		),
	})
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL environment variable not set")
	}
	db, err := sql.Open("postgres", databaseURL)
	if err != nil {
		log.Fatalf("error opening postgres database: %v", err)
	}
	botToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	if botToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN environment variable not set")
	}
	bot := ted.Bot{
		Token: botToken,
		HTTPClient: &http.Client{
			Transport: promhttp.InstrumentRoundTripperDuration(
				httpOutgoingRequestDurationSeconds.MustCurryWith(prometheus.Labels{"service": "telegram"}),
				http.DefaultTransport,
			),
		},
	}
	streetViewStaticApiKey := os.Getenv("STREET_VIEW_STATIC_API_KEY")
	if streetViewStaticApiKey == "" {
		log.Println("warning: STREET_VIEW_STATIC_API_KEY environment variable not set")
	}
	b := bete.Bete{
		Version:                commit,
		StreetViewStaticAPIKey: streetViewStaticApiKey,
		Clock:                  bete.RealClock{},
		BusStops:               bete.SQLBusStopRepository{DB: db},
		Favourites:             bete.SQLFavouriteRepository{DB: db},
		UserActivity:           &bete.UserActivityRepository{DB: db},
		DataMall:               dm,
		Telegram:               bot,
		Notices:                bete.SQLNoticeRepository{DB: db},
		Recaps:                 bete.SQLRecapRepository{DB: db},
		RecapURL:               os.Getenv("RECAP_URL"),
	}
	if b.RecapURL == "" {
		log.Println("warning: RECAP_URL environment variable not set, so users won't be told about their recap")
	}
	// A malformed list or percentage stops the server rather than nudging everyone.
	b.RecapPilot, err = bete.ParseUserIDs(os.Getenv("RECAP_PILOT_USER_IDS"))
	if err != nil {
		log.Fatalf("error parsing RECAP_PILOT_USER_IDS: %v", err)
	}
	b.RecapPercent, err = bete.ParsePercent(os.Getenv("RECAP_NUDGE_PERCENT"))
	if err != nil {
		log.Fatalf("error parsing RECAP_NUDGE_PERCENT: %v", err)
	}
	if len(b.RecapPilot) > 0 || b.RecapPercent > 0 {
		log.Printf("recap nudge limited to %d pilot users and %d%% of everyone", len(b.RecapPilot), b.RecapPercent)
	}
	// public is everything Caddy forwards to, which is every path. Only routes registered here are public: nothing
	// is served from http.DefaultServeMux, where imported packages (net/http/pprof, for one) can register handlers.
	public := http.NewServeMux()
	public.Handle(
		"/telegram/updates",
		promhttp.InstrumentHandlerDuration(
			httpIncomingRequestDurationSeconds.MustCurryWith(prometheus.Labels{"path": "/telegram/updates"}),
			newTelegramWebhookHandler(b),
		),
	)
	login, err := bete.ChooseLoginMethod(bete.LoginConfig{
		Method:      os.Getenv("RECAP_LOGIN"),
		Environment: os.Getenv("ENVIRONMENT"),
		BotToken:    botToken,
		Keys:        bete.NewTelegramKeySet(bete.RealClock{}),
		Clock:       bete.RealClock{},
		Users:       bete.SQLUserLister{DB: db},
	})
	if err != nil {
		log.Fatalf("error configuring login: %v", err)
	}
	web := bete.Web{
		Sessions: bete.NewSessions(botToken, environment != "development", bete.RealClock{}),
		Login:    login,
		Recaps:   bete.SQLRecapRepository{DB: db},
		Data:     bete.SQLUserDataRepository{DB: db, Clock: bete.RealClock{}},
		Clock:    bete.RealClock{},
		Activity: b.UserActivity,
	}
	webMux := http.NewServeMux()
	web.Register(webMux)
	instrumentWeb := func(path string) http.Handler {
		return promhttp.InstrumentHandlerDuration(
			httpIncomingRequestDurationSeconds.MustCurryWith(prometheus.Labels{"path": path}),
			webMux,
		)
	}
	public.Handle("/{$}", instrumentWeb("/"))
	public.Handle("/privacy", instrumentWeb("/privacy"))
	mydataHandler := instrumentWeb("/mydata")
	public.Handle("/mydata", mydataHandler)
	public.Handle("/mydata/", mydataHandler)
	recapHandler := instrumentWeb("/recap")
	public.Handle("/recap", recapHandler)
	public.Handle("/recap/", recapHandler)

	// Metrics get their own listener, on localhost unless METRICS_ADDR says otherwise, so they're never public.
	metricsAddr := os.Getenv("METRICS_ADDR")
	if metricsAddr == "" {
		metricsAddr = "localhost:9091"
	}
	go func() {
		metrics := http.NewServeMux()
		metrics.Handle("/metrics", promhttp.Handler())
		log.Printf("serving metrics on %s", metricsAddr)
		// A metrics failure shouldn't take the bot down, so this only logs.
		log.Printf("error serving metrics: %v", http.ListenAndServe(metricsAddr, metrics))
	}()

	host, hostSet := os.LookupEnv("HOST")
	if !hostSet && environment == "development" {
		host = "localhost"
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	addr := fmt.Sprintf("%s:%s", host, port)
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, public))
}
