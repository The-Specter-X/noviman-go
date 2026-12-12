package main

import (
	"context"
	"encoding/hex"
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
		fmt.Println("noviman [serve | make-admin USERNAME | rotate-staff-key USERNAME | migrate | seed-demo | demo-comic | publish-due | import-comic TRANSLATION_ID DIRECTORY]")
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
	key, err := hex.DecodeString(os.Getenv("NOVIMAN_MFA_KEY"))
	if err != nil || len(key) != 0 && len(key) != 32 {
		return errors.New("NOVIMAN_MFA_KEY must be 32 bytes in hex")
	}
	var sender noviman.MailSender
	if cmd == "serve" {
		sender, err = noviman.SMTP(os.Getenv("NOVIMAN_SMTP_ADDR"), os.Getenv("NOVIMAN_SMTP_FROM"), os.Getenv("NOVIMAN_SMTP_USER"), os.Getenv("NOVIMAN_SMTP_PASSWORD"))
		if err != nil {
			return err
		}
		if sender != nil && (len(key) != 32 || u.Scheme != "https") {
			return errors.New("SMTP delivery requires NOVIMAN_MFA_KEY and HTTPS NOVIMAN_ORIGIN")
		}
		if sender == nil && prod {
			log.Print("SMTP is not configured. Account messages will only be written to the private mail directory.")
		}
	}
	s, e := noviman.Open(noviman.Config{
		SendMail:       sender,
		MFAKey:         key,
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
	if cmd == "migrate" {
		return s.Migrate(ctx)
	}
	if e = s.CheckSchema(ctx); e != nil {
		return e
	}
	if cmd == "serve" && prod && len(key) != 32 {
		return errors.New("configure a persistent NOVIMAN_MFA_KEY before starting production")
	}
	switch cmd {
	case "make-admin", "rotate-staff-key":
		if len(os.Args) != 3 {
			return fmt.Errorf("usage: noviman %s USERNAME", cmd)
		}
		if cmd == "make-admin" {
			return s.MakeAdmin(ctx, os.Args[2])
		}
		terminal, err := os.Stdout.Stat()
		if err != nil || terminal.Mode()&os.ModeCharDevice == 0 {
			return errors.New("use an interactive terminal for factor rotation")
		}
		key, err := s.RotateStaffKey(ctx, os.Args[2])
		if err == nil {
			fmt.Print(noviman.TerminalQR(os.Args[2], key))
			fmt.Println("Authenticator setup key (shown once):", key)
		}
		return err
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
	mailDone := make(chan struct{})
	go func() {
		defer close(mailDone)
		if s.Config.SendMail == nil {
			return
		}
		for workerCtx.Err() == nil {
			sent, err := s.DeliverMail(workerCtx)
			if err != nil {
				log.Print("account mail delivery pending, check mail configuration and database connectivity")
			}
			if !sent {
				select {
				case <-workerCtx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
		}
	}()
	done := make(chan struct{})
	defer func() { stop(); <-done; <-mailDone }()
	go func() {
		defer close(done)
		delivery := time.NewTicker(3 * time.Second)
		defer delivery.Stop()
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-delivery.C:
				if err := s.DeliverNotifications(workerCtx, 8); err != nil {
					log.Printf("notification delivery: %v", err)
				}
			case <-tick.C:
				if err := s.CleanRemovedMedia(workerCtx); err != nil {
					log.Printf("media cleanup: %v", err)
				}
				if _, e := s.PublishDue(workerCtx); e != nil {
					log.Printf("scheduled publishing: %v", e)
				}
				for _, table := range []string{"sessions", "mail_links"} {
					if _, e := s.DB.ExecContext(workerCtx, "DELETE FROM "+table+" WHERE expires<=now()"); e != nil {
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
