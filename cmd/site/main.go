// Command site is the argeros.net server: the home page and the apps under it, over plain HTTP
// behind Traefik, with /healthz on a separate address.
//
//	go run ./cmd/site -data .scratch/data
//
// `site enroll-host -name Grace -email grace@example.com` (with the server's -data and -base-url)
// prints a one-time link that gives a host a passkey.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // -tz works in an image with no zoneinfo

	"argeros.net"
	"argeros.net/internal/events"
	"argeros.net/internal/hosts"
	"argeros.net/internal/mail"
	"argeros.net/internal/site"
	"argeros.net/internal/store"
)

type config struct {
	addr, healthAddr string
	dataDir          string
	baseURL          *url.URL
	trustedProxies   []netip.Prefix
	logLevel         slog.Level
	location         *time.Location
}

func parseFlags(args []string, stderr io.Writer) (config, error) {
	var c config
	fs := flag.NewFlagSet("site", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&c.addr, "addr", ":8080", "HTTP listen address")
	fs.StringVar(&c.healthAddr, "health-addr", ":8081", "listen address for /healthz")
	dataDir, baseURL := siteFlags(fs)
	trusted := fs.String("trusted-proxies", "10.42.0.0/16", "comma-separated CIDRs whose X-Forwarded-For is trusted")
	fs.TextVar(&c.logLevel, "log-level", slog.LevelInfo, "minimum log level: DEBUG, INFO, WARN or ERROR")
	tz := fs.String("tz", "", "the site's time zone, an IANA name like Europe/Copenhagen (default the server's local zone)")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	c.dataDir = *dataDir
	var err error
	if c.baseURL, err = parseBaseURL(*baseURL); err != nil {
		return c, err
	}
	if c.trustedProxies, err = site.ParsePrefixes(*trusted); err != nil {
		return c, fmt.Errorf("-trusted-proxies: %w", err)
	}
	c.location = time.Local
	if *tz != "" {
		if c.location, err = time.LoadLocation(*tz); err != nil {
			return c, fmt.Errorf("-tz: %w", err)
		}
	}
	return c, nil
}

// siteFlags are the flags of every command that opens the site's store: the server and
// enroll-host must agree on them.
func siteFlags(fs *flag.FlagSet) (dataDir, baseURL *string) {
	dataDir = fs.String("data", "./data", "data directory (the database lives here)")
	baseURL = fs.String("base-url", "http://localhost:8080", "the site's public URL, for links in emails")
	return dataDir, baseURL
}

func parseBaseURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("-base-url %q: want an absolute http(s) URL with no path", s)
	}
	u.Path = ""
	return u, nil
}

// enrollHost is `site enroll-host`: it creates a host (or finds the one with that email) and prints
// a one-time link that registers a passkey for them.
func enrollHost(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("site enroll-host", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir, base := siteFlags(fs)
	name := fs.String("name", "", "the host's name, as the site shows it")
	email := fs.String("email", "", "the host's email address, which identifies them")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	baseURL, err := parseBaseURL(*base)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, *dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	hs, err := hosts.New(st, baseURL)
	if err != nil {
		return err
	}
	token, err := hs.Enroll(ctx, *name, *email)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stderr, "Send %s this link. It works once, for %d hours, and replaces any link they had:\n",
		*name, int(hosts.EnrolmentLifetime.Hours()))
	_, err = fmt.Fprintf(stdout, "%s/hosts/enroll/%s\n", baseURL, token)
	return err
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "enroll-host" {
		if err := enrollHost(context.Background(), os.Args[2:], os.Stdout, os.Stderr); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return
			}
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	c, err := parseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: c.logLevel}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, c, logger); err != nil {
		logger.Error("exiting", "err", err)
		os.Exit(1)
	}
}

// apps are the apps the site mounts. Adding one is a line here.
func apps(h *hosts.Hosts) []site.App {
	return []site.App{
		h,
		events.New(), // after hosts: events reference hosts_hosts
	}
}

// newHandler opens the store in c.dataDir, creating it if needed, and builds the site's handler
// on it, and returns the apps with work of their own to run. The caller closes the store.
func newHandler(ctx context.Context, c config, mailer mail.Mailer, logger *slog.Logger) (http.Handler, *store.Store, []site.Runner, error) {
	st, err := store.Open(ctx, c.dataDir)
	if err != nil {
		return nil, nil, nil, err
	}
	hs, err := hosts.New(st, c.baseURL)
	if err != nil {
		_ = st.Close()
		return nil, nil, nil, err
	}
	mounted := apps(hs)
	var runners []site.Runner
	for _, app := range mounted {
		if r, ok := app.(site.Runner); ok {
			runners = append(runners, r)
		}
	}
	h, err := site.New(ctx, site.Config{
		Static: argeros.Static,
		Apps:   mounted,
		Deps: site.Deps{
			Store:    st,
			Mailer:   mailer,
			Logger:   logger,
			BaseURL:  c.baseURL,
			Hosts:    hs,
			Data:     c.dataDir,
			Location: c.location,
		},
		TrustedProxies: c.trustedProxies,
	})
	if err != nil {
		_ = st.Close()
		return nil, nil, nil, err
	}
	return h, st, runners, nil
}

// newMailer is the mailer the environment configures: SMTP with SMTP_HOST set, the log without.
func newMailer(getenv func(string) string, logger *slog.Logger) (mail.Mailer, error) {
	m, err := mail.FromEnv(getenv, logger)
	if err != nil {
		return nil, err
	}
	switch m := m.(type) {
	case *mail.SMTP:
		logger.Info("mail over SMTP", "host", m.Host, "port", m.Port, "from", m.From.String())
	default:
		logger.Info("mail goes to the log: SMTP_HOST is unset")
	}
	return m, nil
}

func run(ctx context.Context, c config, logger *slog.Logger) (err error) {
	mailer, err := newMailer(os.Getenv, logger)
	if err != nil {
		return err
	}
	handler, st, runners, err := newHandler(ctx, c, mailer, logger)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()
	// The apps' own work (reminders) stops with the server, before the store closes.
	work, stopWork := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stopWork()
	for _, r := range runners {
		wg.Go(func() { r.Run(work) })
	}

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	health := &http.Server{
		Handler:           site.Health(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    4 << 10,
	}

	ln, err := net.Listen("tcp", c.addr)
	if err != nil {
		return err
	}
	healthLn, err := net.Listen("tcp", c.healthAddr)
	if err != nil {
		_ = ln.Close()
		return err
	}

	errs := make(chan error, 2)
	go func() { errs <- srv.Serve(ln) }()
	go func() { errs <- health.Serve(healthLn) }()
	logger.Info("listening", "addr", ln.Addr().String(), "health_addr", healthLn.Addr().String(), "base_url", c.baseURL.String())

	select {
	case <-ctx.Done():
		logger.Info("shutting down")
	case err := <-errs:
		logger.Error("server stopped", "err", err)
	}
	sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return errors.Join(srv.Shutdown(sctx), health.Shutdown(sctx))
}
