// Command recapblast messages every regular user once, telling them their
// yearly recap is ready. Users it has already messaged, by an earlier run or
// by the bot's own nudge, are skipped, so it is safe to run again.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	_ "github.com/lib/pq"
	"github.com/yi-jiayu/ted"

	"github.com/yi-jiayu/bete"
)

func main() {
	dryRun := flag.Bool("dry-run", false, "list who would be messaged without messaging anyone")
	minDays := flag.Int("min-days", 20, "how many days of the year a user must have checked a bus stop on")
	sinceFlag := flag.String("since", "", "only users who checked a bus stop on or after this date, YYYY-MM-DD (default: 1 October of the recap year)")
	flag.Parse()

	recapURL := os.Getenv("RECAP_URL")
	if recapURL == "" {
		log.Fatal("RECAP_URL environment variable not set")
	}
	botToken := os.Getenv("TELEGRAM_BOT_TOKEN")
	if botToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN environment variable not set")
	}
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("error opening postgres database: %v", err)
	}
	defer db.Close()

	sgt := time.FixedZone("SGT", 8*3600)
	year := bete.RecapYear(time.Now())
	since := time.Date(year, time.October, 1, 0, 0, 0, 0, sgt)
	if *sinceFlag != "" {
		since, err = time.ParseInLocation("2006-01-02", *sinceFlag, sgt)
		if err != nil {
			log.Fatalf("invalid -since: %v", err)
		}
	}

	ctx := context.Background()
	recaps := bete.SQLRecapRepository{DB: db}
	ids, err := recaps.BlastCandidates(ctx, year, *minDays, since, bete.RecapNotice(year))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d users with at least %d active days in %d, since %s, not yet messaged\n", len(ids), *minDays, year, since.Format("2006-01-02"))
	if *dryRun {
		for _, id := range ids {
			fmt.Println(id)
		}
		return
	}

	res, err := bete.BlastRecapNotice(ctx, ted.Bot{Token: botToken}, bete.SQLNoticeRepository{DB: db}, ids, year, recapURL, 100*time.Millisecond)
	fmt.Printf("sent %d, skipped %d, failed %d\n", res.Sent, res.Skipped, res.Failed)
	if err != nil {
		log.Fatal(err)
	}
}
