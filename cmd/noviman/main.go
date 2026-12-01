package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/The-Specter-X/noviman-go/internal/noviman"
)

func env(key, fallback string) string {
	if s := os.Getenv(key); s != "" {
		return s
	}
	return fallback
}
func run() error {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		fmt.Println("noviman [serve | migrate | seed-demo | demo-comic | publish-due | import-comic TRANSLATION_ID DIRECTORY]")
		return nil
	}
	listen := env("NOVIMAN_LISTEN", "127.0.0.1:8000")
	origin := env("NOVIMAN_ORIGIN", "http://127.0.0.1:8000")
	prod := env("NOVIMAN_ENV", "local") != "local"
	u, e := url.Parse(origin)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && (u.Scheme != "http" || prod)) {
		return errors.New("invalid NOVIMAN_ORIGIN (production requires HTTPS)")
	}
	proxies, e := noviman.ParseTrustedProxies(os.Getenv("NOVIMAN_TRUSTED_PROXIES"))
	if e != nil {
		return fmt.Errorf("NOVIMAN_TRUSTED_PROXIES: %w", e)
	}
	s, e := noviman.Open(noviman.Config{
		Driver:         os.Getenv("NOVIMAN_DB"),
		DSN:            os.Getenv("NOVIMAN_DSN"),
		DataDir:        env("NOVIMAN_DATA", "var"),
		Origin:         origin,
		Production:     prod,
		TrustedProxies: proxies,
	})
	if e != nil {
		return e
	}
	defer s.DB.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if e = s.Migrate(ctx); e != nil {
		return e
	}
	switch cmd {
	case "migrate":
		return nil
	case "seed-demo":
		return s.SeedDemo(ctx)
	case "demo-comic":
		return s.DemoComic(ctx)
	case "publish-due":
		n, e := s.PublishDue(ctx)
		if e == nil {
			log.Printf("published %d translations", n)
		}
		return e
	case "import-comic":
		if len(os.Args) != 4 {
			return errors.New("usage: noviman import-comic TRANSLATION_ID DIRECTORY")
		}
		id, e := strconv.ParseInt(os.Args[2], 10, 64)
		if e != nil || id < 1 {
			return errors.New("invalid translation id")
		}
		return s.ImportComic(ctx, id, os.Args[3])
	case "serve":
		return serve(ctx, s, listen)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}
func serve(ctx context.Context, s *noviman.Store, addr string) error {
	srv := &http.Server{Addr: addr, Handler: noviman.NewServer(s), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second}
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	defer func() { stop(); <-done }()
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-tick.C:
				if _, e := s.PublishDue(workerCtx); e != nil {
					log.Printf("scheduled publishing: %v", e)
				}
				for _, table := range []string{"go_sessions", "go_mail_links"} {
					if _, e := s.DB.ExecContext(workerCtx, "DELETE FROM "+table+" WHERE expires<=?", time.Now().Unix()); e != nil {
						log.Print(e)
					}
				}
			}
		}
	}()
	stopped := make(chan error, 1)
	go func() { log.Printf("listening at %s", addr); stopped <- srv.ListenAndServe() }()
	select {
	case e := <-stopped:
		return e
	case <-ctx.Done():
		deadline, finish := context.WithTimeout(context.Background(), 10*time.Second)
		defer finish()
		return srv.Shutdown(deadline)
	}
}
func main() {
	if e := run(); e != nil {
		log.Fatal(e)
	}
}
