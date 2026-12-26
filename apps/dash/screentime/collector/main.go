// screentime-collector reads the local ActivityWatch server and sends each day's
// time per app and website to dash. See ../README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	interval = 5 * time.Minute
	numDays  = 7
)

func main() {
	hostname, _ := os.Hostname()
	c := &collector{
		client: &http.Client{Timeout: time.Minute},
		now:    time.Now,
		host:   os.Hostname,
		out:    os.Stdout,
	}
	flag.StringVar(&c.dashURL, "dash", "https://tekindar.tail14cac9.ts.net:10000", "dash URL")
	flag.StringVar(&c.awURL, "aw", "http://localhost:5600", "ActivityWatch URL")
	flag.StringVar(&c.device, "device", hostname, "device name shown in dash")
	flag.BoolVar(&c.dryRun, "dry-run", false, "print the payload instead of sending it")
	once := flag.Bool("once", false, "collect once and exit, non-zero on failure")
	logPath := flag.String("log", "", "append logs to this file instead of stderr")
	flag.Parse()

	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			log.Fatal(err)
		}
		log.SetOutput(f)
	}
	if strings.TrimSpace(c.device) == "" {
		log.Fatal("no hostname found, set -device")
	}

	working := false
	for {
		n, err := c.run(context.Background())
		switch {
		case err != nil:
			log.Printf("failed: %v", err)
		case c.dryRun:
			log.Printf("dry run: %d days, nothing sent", n)
		case !working:
			log.Printf("sent %d days to %s as %q", n, c.dashURL, c.device)
		}
		if *once {
			if err != nil {
				os.Exit(1)
			}
			return
		}
		working = err == nil
		time.Sleep(interval)
	}
}

// run collects the last numDays local days and sends each one that has activity.
// It returns how many days were sent.
func (c *collector) run(ctx context.Context) (int, error) {
	host, err := c.host()
	if err != nil {
		return 0, err
	}
	days := lastDays(c.now(), numDays)
	all := span{days[0].start, days[len(days)-1].end}
	a, err := c.load(ctx, host, all)
	if err != nil {
		return 0, err
	}
	sent := 0
	var failed []error
	for _, d := range days {
		// dash replaces the whole day, so a day ActivityWatch knows nothing about must not be sent.
		if !a.recorded(d.span) {
			continue
		}
		rows := a.rows(d.span)
		if len(rows) == 0 {
			continue
		}
		err := c.send(ctx, d.name, rows)
		var rejected statusError
		if errors.As(err, &rejected) {
			failed = append(failed, err)
			continue
		}
		if err != nil {
			return sent, err
		}
		sent++
	}
	return sent, errors.Join(failed...)
}
