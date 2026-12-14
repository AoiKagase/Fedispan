package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"example.com/fedispan/internal/config"
	"example.com/fedispan/internal/datalock"
	"example.com/fedispan/internal/displaytime"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/mkqadapter"
	"example.com/fedispan/internal/relay"
	"example.com/fedispan/internal/store"
	"example.com/fedispan/internal/version"
	"example.com/fedispan/internal/webui"
	"flag"
	"fmt"
	"io"
	"log/slog"
	_ "modernc.org/sqlite"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

type Config struct {
	Friendica              friendicaConfig        `json:"friendica_relay"`
	OutboundProxy          federation.ProxyConfig `json:"outbound_proxy"`
	DiskMinFreeMB          int                    `json:"disk_min_free_mb"`
	DiskWarnFreeMB         int                    `json:"disk_warn_free_mb"`
	DatabaseMaxMB          int                    `json:"database_max_mb"`
	BaseURL                string                 `json:"base_url"`
	Listen                 string                 `json:"listen"`
	DataDir                string                 `json:"data_dir"`
	RedisAddr              string                 `json:"redis_addr"`
	RedisPrefix            string                 `json:"redis_prefix"`
	Workers                int                    `json:"workers"`
	BatchSize              int                    `json:"batch_size"`
	ParticipationPolicy    string                 `json:"participation_policy"`
	AllowedHosts           []string               `json:"allowed_hosts"`
	MutualPeers            []config.MutualPeer    `json:"mutual_peers"`
	AutoApprove            bool                   `json:"auto_approve"`
	TerminalRetentionDays  int                    `json:"terminal_retention_days"`
	ReceiptRetentionDays   int                    `json:"receipt_retention_days"`
	SignatureFormat        string                 `json:"signature_format"`
	OriginalRetentionHours int                    `json:"original_retention_hours"`
}

func (c Config) manualApproval() bool { return c.ParticipationPolicy == "manual_approval" }

func load(path string) (Config, error) {
	c := Config{ParticipationPolicy: "invite_only", Listen: "127.0.0.1:8080", DataDir: "./data", RedisAddr: "127.0.0.1:6379", RedisPrefix: "fedispan", Workers: 16, BatchSize: 64, TerminalRetentionDays: 30, ReceiptRetentionDays: 90, OriginalRetentionHours: 24}
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 1<<20))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&c); e != nil {
		return c, e
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return c, fmt.Errorf("trailing config data")
	}
	if runtime.GOOS != "windows" && (c.OutboundProxy.Username != "" || c.OutboundProxy.Password != "") {
		info, err := f.Stat()
		if err != nil {
			return c, fmt.Errorf("proxy credential configuration cannot be inspected")
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return c, fmt.Errorf("proxy credential configuration requires owner-only file permissions")
		}
	}
	c.OutboundProxy, e = federation.ResolveProxyCredentials(c.OutboundProxy, os.LookupEnv)
	if e != nil {
		return c, e
	}
	c.BaseURL = strings.TrimSuffix(c.BaseURL, "/")
	u, e := federation.URL(c.BaseURL)
	if e != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Port() != "" {
		return c, fmt.Errorf("base_url must be an HTTPS DNS origin without port/path/query")
	}
	if c.Workers < 1 || c.Workers > 128 || c.BatchSize < 1 || c.BatchSize > 1000 || len(c.AllowedHosts) > 100 || c.DataDir == "" || c.RedisAddr == "" || c.RedisPrefix == "" || strings.Contains(c.RedisPrefix, ":") {
		return c, fmt.Errorf("invalid config limits or Redis prefix")
	}
	if c.TerminalRetentionDays < 7 || c.TerminalRetentionDays > 3650 || c.ReceiptRetentionDays < c.TerminalRetentionDays || c.ReceiptRetentionDays > 3650 {
		return c, fmt.Errorf("invalid retention limits")
	}
	if c.SignatureFormat != "" && c.SignatureFormat != "legacy" && c.SignatureFormat != "rfc9421" {
		return c, fmt.Errorf("invalid signature_format")
	}
	if c.OriginalRetentionHours < 1 || c.OriginalRetentionHours > 168 {
		return c, fmt.Errorf("invalid original_retention_hours")
	}
	if c.ParticipationPolicy != "invite_only" && !c.manualApproval() {
		return c, fmt.Errorf("participation_policy must be invite_only or manual_approval")
	}
	if c.AutoApprove {
		return c, fmt.Errorf("administrator approval is required; auto_approve must be false")
	}
	if c.DiskMinFreeMB == 0 {
		c.DiskMinFreeMB = 256
	}
	if c.DiskWarnFreeMB == 0 {
		c.DiskWarnFreeMB = 512
	}
	if c.DatabaseMaxMB == 0 {
		c.DatabaseMaxMB = 10240
	}
	if c.DiskMinFreeMB < 64 || c.DiskWarnFreeMB < c.DiskMinFreeMB || c.DatabaseMaxMB < 64 || c.DiskWarnFreeMB > 1<<30 || c.DatabaseMaxMB > 1<<30 {
		return c, fmt.Errorf("invalid storage capacity limits")
	}
	for _, h := range c.AllowedHosts {
		if federation.Host("https://"+h) != h || h == u.Hostname() {
			return c, fmt.Errorf("invalid allowed host")
		}
	}
	if err := c.validateFriendica(); err != nil {
		return c, err
	}
	return c, config.ValidateMutualPeers(c.MutualPeers, c.BaseURL, c.AllowedHosts)
}
func initKey(path string) error {
	if _, e := os.Stat(path); e == nil {
		return nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	k, e := rsa.GenerateKey(rand.Reader, 3072)
	if e != nil {
		return e
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	if e = pem.Encode(f, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	return f.Close()
}
func readKey(path string) (*rsa.PrivateKey, error) {
	info, e := os.Stat(path)
	if e != nil {
		return nil, e
	}
	if info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("key must not be group/world accessible")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	p, _ := pem.Decode(b)
	if p == nil {
		return nil, fmt.Errorf("invalid key PEM")
	}
	return x509.ParsePKCS1PrivateKey(p.Bytes)
}
func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}
func run() error {
	flags := flag.NewFlagSet("fedispan", flag.ContinueOnError)
	path := flags.String("config", "config.json", "configuration file")
	if e := flags.Parse(os.Args[1:]); e != nil {
		return e
	}
	args := flags.Args()
	if len(args) == 0 {
		return fmt.Errorf("usage: fedispan -config config.json version|init|init-friendica|discovery|serve|members|mutual COMMAND|approve ACTOR|suspend ACTOR|unblock ACTOR|stats|audit-ownership|check-invitations|exclude-uninvited HOST...|exclude-uninvited --resume|exclude-uninvited --force-abandon-reverse HOST FOLLOW_ID REVERSE_ID UNDO_DELIVERY_ID UNDO_GENERATION|deliveries STATE|retry DELIVERY_ID|backup DIRECTORY|restore DIRECTORY")
	}
	if args[0] == "version" {
		if len(args) != 1 {
			return fmt.Errorf("version takes no arguments")
		}
		_, err := fmt.Fprintln(os.Stdout, version.Name+" "+version.Version)
		return err
	}
	if args[0] == "hash-password" {
		if len(args) != 1 {
			return fmt.Errorf("hash-password takes no arguments; supply FEDISPAN_ADMIN_PASSWORD")
		}
		hash, err := webui.PasswordHash(os.Getenv("FEDISPAN_ADMIN_PASSWORD"))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, hash)
		return err
	}
	c, e := load(*path)
	if e != nil {
		return e
	}
	ctx := context.Background()
	if args[0] == "restore" {
		if len(args) != 2 {
			return fmt.Errorf("backup directory required")
		}
		return restoreData(ctx, args[1], c.DataDir, c.BaseURL)
	}
	keyPath := filepath.Join(c.DataDir, "actor.pem")
	dbPath := filepath.Join(c.DataDir, "fedispan.sqlite3")
	if _, err := os.Stat(filepath.Join(c.DataDir, "relay.sqlite3")); err == nil {
		return fmt.Errorf("legacy database found: stop the service, back up SQLite and actor key, and migrate to fedispan.sqlite3 before continuing")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check legacy database: %w", err)
	}
	if args[0] == "init" {
		if e = os.MkdirAll(c.DataDir, 0700); e != nil {
			return e
		}
	}
	lock, e := datalock.Acquire(c.DataDir)
	if e != nil {
		return e
	}
	defer lock.Close()
	if args[0] == "discovery" {
		if len(args) != 1 {
			return fmt.Errorf("discovery takes no arguments")
		}
		return serveDiscovery(c, dbPath, keyPath)
	}
	var review store.InvitationReport
	var force *store.ReverseAbandonment
	resume := len(args) == 2 && args[1] == "--resume"
	if args[0] == "check-invitations" || args[0] == "exclude-uninvited" {
		check := args[0] == "check-invitations"
		if check && len(args) != 1 {
			return fmt.Errorf("check-invitations takes no arguments")
		}
		if !check && !resume && c.manualApproval() {
			return fmt.Errorf("new invitation exclusions require invite_only; use suspend to block a participant")
		}
		if !check && !resume {
			force, e = parseReverseAbandonment(args[1:])
			if e != nil {
				return e
			}
			if force == nil {
				if err := validateExclusionArgs(args[1:]); err != nil {
					return err
				}
			}
		}
		review, e = inspectInvitations(ctx, c, dbPath, keyPath)
		if e != nil {
			return e
		}
		if check {
			if err := printJSON(struct {
				store.InvitationReport
				Count int `json:"excluded_count"`
			}{review, len(review.Excluded)}); err != nil {
				return err
			}
			return review.Gate()
		}
		if force != nil {
			if _, err := review.ForceTarget(*force); err != nil {
				return fmt.Errorf("unresolved contract mismatch or pending cleanup; run check-invitations")
			}
			if _, err := fmt.Fprintln(os.Stderr, "Warning: remote removal is unverified. The Follow may remain on the remote server."); err != nil {
				return err
			}
		} else if resume {
			if review.Pending == 0 {
				return nil
			}
		} else {
			if err := review.ValidateTargets(args[1:]); err != nil {
				return err
			}
			for _, target := range review.Excluded {
				if _, err := fmt.Fprintf(os.Stdout, "Ending membership for %s permanently. Eligible prior recipients may receive reference Undo after restart. Remote removal is not guaranteed.\n", target.Host); err != nil {
					return err
				}
			}
		}
	}
	if args[0] == "audit-ownership" {
		if len(args) != 1 {
			return fmt.Errorf("audit-ownership takes no arguments")
		}
		audit, err := store.AuditOwnershipFile(ctx, dbPath, c.BaseURL)
		if err != nil {
			return err
		}
		return printJSON(audit)
	}
	if args[0] == "init" {
		if _, dbErr := os.Stat(dbPath); dbErr == nil {
			if _, keyErr := os.Stat(keyPath); keyErr != nil {
				return fmt.Errorf("existing database requires original actor key: %w", keyErr)
			}
		}
		if e = initKey(keyPath); e != nil {
			return e
		}
	} else {
		if _, e = os.Stat(dbPath); e != nil {
			return fmt.Errorf("run init first: %w", e)
		}
	}
	s, e := store.Open(ctx, dbPath, c.BaseURL)
	if e != nil {
		return e
	}
	defer s.Close()
	if c.manualApproval() {
		s.EnableManualApproval()
	}
	s.ConfigureStorage(store.StorageLimits{MinFreeBytes: uint64(c.DiskMinFreeMB) << 20, WarnFreeBytes: uint64(c.DiskWarnFreeMB) << 20, MaxDatabaseBytes: uint64(c.DatabaseMaxMB) << 20})
	if e := bindKey(ctx, s, keyPath); e != nil {
		return e
	}
	switch args[0] {
	case "init-friendica":
		if len(args) != 1 {
			return fmt.Errorf("init-friendica takes no arguments")
		}
		return initFriendica(ctx, s, c)
	case "exclude-uninvited":
		if force != nil {
			return s.ForceAbandonReverse(ctx, invitedHosts(c), review, *force)
		}
		if resume {
			e = s.ResumeInvitationExclusions(ctx)
		} else {
			e = s.ExcludeUninvited(ctx, invitedHosts(c), review, args[1:])
		}
		if e != nil {
			return fmt.Errorf("exclusion incomplete; run check-invitations before retrying")
		}
		return nil
	case "backup":
		if len(args) != 2 {
			return fmt.Errorf("backup destination required")
		}
		return backupData(ctx, s, c.DataDir, args[1], c.BaseURL)
	case "init":
		return printJSON(map[string]string{"data_dir": c.DataDir, "actor": c.BaseURL + "/actor"})
	case "mutual":
		return mutualCommand(ctx, s, c, args[1:])
	case "members":
		m, e := s.Members(ctx)
		if e != nil {
			return e
		}
		return printJSON(m)
	case "stats":
		m, e := s.Stats(ctx)
		if e != nil {
			return e
		}
		return printJSON(m)
	case "deliveries":
		if len(args) != 2 {
			return fmt.Errorf("state required: pending|queued|sent|dead|cancelled")
		}
		switch args[1] {
		case "pending", "queued", "sent", "dead", "cancelled":
		default:
			return fmt.Errorf("unknown delivery state")
		}
		rows, e := s.Deliveries(ctx, args[1], 100)
		if e != nil {
			return e
		}
		return printJSON(rows)
	case "approve", "reject", "suspend", "unblock", "opt-out", "listing-show", "listing-hide", "retry":
		if len(args) != 2 {
			return fmt.Errorf("argument required")
		}
		switch args[0] {
		case "approve":
			allowed, err := s.HostPermitted(ctx, invitedHosts(c), federation.Host(args[1]))
			if err != nil {
				return err
			}
			if !allowed {
				return fmt.Errorf("host not invited")
			}
			return s.Approve(ctx, args[1])
		case "reject":
			return s.Reject(ctx, args[1])
		case "listing-show":
			return fmt.Errorf("record listing consent through the authenticated administration interface")
		case "listing-hide":
			return s.SetPublicListing(ctx, args[1], false)
		case "suspend", "opt-out":
			return s.Suspend(ctx, args[1])
		case "unblock":
			return s.Unblock(ctx, args[1])
		default:
			return s.Retry(ctx, args[1])
		}
	case "serve":
		return serve(c, s, keyPath)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
func serve(c Config, s *store.Store, keyPath string) error {
	allowed := invitedHosts(c)
	checkCtx, checkDone := context.WithTimeout(context.Background(), 15*time.Second)
	err := s.CheckInvitations(checkCtx, allowed)
	if err == nil {
		err = s.ValidateMutual(checkCtx, peerSettings(c))
	}
	var friendicaKey *rsa.PrivateKey
	if err == nil {
		friendicaKey, err = c.servingFriendicaKey(checkCtx, s)
	}
	checkDone()
	if err != nil {
		return err
	}
	k, e := readKey(keyPath)
	if e != nil {
		return e
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	startup, done := context.WithTimeout(ctx, 15*time.Second)
	adapter, e := mkqadapter.Open(startup, c.RedisAddr, os.Getenv("FEDISPAN_REDIS_PASSWORD"), c.RedisPrefix, c.Workers)
	done()
	if e != nil {
		return e
	}
	defer adapter.Close()
	a := relay.New(s, c.BaseURL, k, allowed, c.AutoApprove)
	a.MutualPeers = c.MutualPeers
	a.FriendicaKey = friendicaKey
	a.FriendicaPeers = c.friendicaPeers()
	outbound, e := federation.NewOutboundClients(c.OutboundProxy)
	if e != nil {
		return e
	}
	defer outbound.CloseIdleConnections()
	a.HTTP = federation.WithFetchLimits(outbound.Fetch)
	a.DeliveryHTTP = outbound.Delivery
	a.Outbound = outbound
	a.SignatureFormat = c.SignatureFormat
	a.OriginalRetention = time.Duration(c.OriginalRetentionHours) * time.Hour
	handler, e := webui.New(s, c.BaseURL, allowed, adapter.Ready, os.Getenv("FEDISPAN_ADMIN_PASSWORD_HASH"), a.Routes(), webui.WithOutboundProxy(outbound))
	if e != nil {
		return e
	}
	// Admission windows and SQLite expiry are deployed together. The public
	// job identity and mkq retry policy remain unchanged.
	s.EnableEnqueueWindows()
	worker, e := adapter.Start(c.Workers, a.Deliver)
	if e != nil {
		return e
	}
	pumpCtx, pumpStop := context.WithCancel(context.Background())
	pumpDone := make(chan struct{})
	go func() { defer close(pumpDone); relay.RunOutbox(pumpCtx, s, adapter, adapter, c.BatchSize) }()
	maintenanceDone := make(chan struct{})
	if err := s.SampleQueue(ctx, time.Now()); err != nil {
		slog.Warn("queue sampling failed")
	}
	go func() {
		defer close(maintenanceDone)
		relay.RunMaintenance(pumpCtx, s, c.TerminalRetentionDays, c.ReceiptRetentionDays)
	}()
	metadataDone := make(chan struct{})
	go func() {
		defer close(metadataDone)
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-pumpCtx.Done():
				return
			case <-timer.C:
				if err := a.RefreshMetadata(pumpCtx); err != nil && pumpCtx.Err() == nil {
					slog.Warn("metadata refresh failed")
				}
				timer.Reset(5 * time.Minute)
			}
		}
	}()
	server := &http.Server{Addr: c.Listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	errs := make(chan error, 1)
	go func() { slog.Info("relay listening", "address", c.Listen); errs <- server.ListenAndServe() }()
	var serverErr error
	select {
	case <-ctx.Done():
	case serverErr = <-errs:
	}
	shutdownErr := stopRelay(server, worker, pumpStop, []<-chan struct{}{pumpDone, maintenanceDone, metadataDone}, defaultStopBudgets)
	if errors.Is(serverErr, http.ErrServerClosed) {
		serverErr = nil
	}
	return errors.Join(serverErr, shutdownErr)
}

func logHandler(w io.Writer) slog.Handler {
	return slog.NewTextHandler(w, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Value.Kind() == slog.KindTime {
				return slog.Time(a.Key, displaytime.JST(a.Value.Time()))
			}
			return a
		},
	})
}

func main() {
	slog.SetDefault(slog.New(logHandler(os.Stderr)))
	if e := run(); e != nil {
		slog.Error("relay", "error", e)
		os.Exit(1)
	}
}
