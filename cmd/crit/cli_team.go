package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/clicmd"
	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
	"github.com/tomasz-tomczyk/crit/internal/team/inbox"
	"github.com/tomasz-tomczyk/crit/internal/teamaccess"
	"github.com/tomasz-tomczyk/crit/plugins"
)

func runTeamInbox(args []string) { clicmd.Exit(teamInbox(args)) }

func teamInbox(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, err := adapter.Load(home)
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("inbox", flag.ContinueOnError)
	checkUpdates := flags.Bool("check-updates", false, "check for a new stable tag on startup")
	port := flags.Int("port", cfg.Port, "loopback port (0 selects a free port)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("use crit-team inbox [--port PORT]")
	}
	assets, err := cfg.UI("inbox")
	if err != nil {
		return err
	}
	// Keep browser audio only for existing opt-ins until an explicit sound selection.
	if cfg.Notifications && cfg.Sound == "" {
		assets["browser.js"] = plugins.BrowserSound()
	} else {
		assets["browser.js"] = nil
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	defer listener.Close()
	actual := listener.Addr().(*net.TCPAddr).Port
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	var frameKey string
	assets["sequence.js"] = []byte("// Sequence disabled.\n")
	embed, sequence, err := cfg.InboxView()
	if err != nil {
		return err
	}
	if embed {
		if actual < 1024 {
			return errors.New("embedded Inbox requires a port above 1023")
		}
		if _, err := rand.Read(random[:]); err != nil {
			return err
		}
		frameKey = base64.RawURLEncoding.EncodeToString(random[:])
		if len(sequence) > 0 {
			assets["sequence.js"] = sequence
		}
	}
	unregister, err := (adapter.LocalStore{Home: home}).RegisterInbox(actual, frameKey)
	if err != nil {
		return err
	}
	defer unregister()
	queue := team.Queue{FrameKey: frameKey, DisableDelta: !cfg.Enabled("incremental-review"),
		Store: adapter.LocalStore{Home: home}, Sources: cfg.ReviewSources(),
		Reopen: adapter.GitReview{Home: home}, Priorities: cfg.Priorities, Followup: cfg.Enabled("review-followup"), SizeHints: cfg.Enabled("review-estimator") || cfg.Enabled("review-priority") || len(sequence) > 0,
	}
	server := &http.Server{
		Handler:           inbox.Handler(queue, actual, cfg.Refresh, cfg.Notifications, token, assets, cfg.AssignmentUpdates(), adapter.QueueExtensions(home, queue), updateNotice(home)),
		ReadHeaderTimeout: 4 * time.Second, IdleTimeout: 60 * time.Second, // Source resolution can take 120s and opening the pinned range another 140s.
		WriteTimeout: 270 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	url := "http://" + listener.Addr().String() + "/#key=" + token
	fmt.Println(url)
	if *checkUpdates {
		checkCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		done := make(chan struct{})
		defer func() { cancel(); <-done }()
		go func() {
			defer close(done)
			if err := plugins.Upgrade(checkCtx, "update", version, []string{"--check"}, managedSkill(teamSkill)); err != nil && checkCtx.Err() == nil {
				fmt.Fprintln(os.Stderr, "Could not check for updates:", err)
			}
		}()
	}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runTeam(args []string) { clicmd.Exit(teamCommand(args)) }

func teamCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("use crit-team team list, current, open, guide, result or cleanup")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	switch args[0] {
	case "current":
		if len(args) != 3 || args[1] != "--session" {
			return errors.New("use crit-team team current --session ID")
		}
		card, err := (adapter.GitReview{Home: home}).Current(ctx, args[2])
		if err != nil {
			return err
		}
		return writeRound(card)
	case "list":
		if len(args) != 1 {
			return errors.New("use crit-team team list")
		}
		cfg, err := adapter.Load(home)
		if err != nil {
			return err
		}
		queue := team.Queue{DisableDelta: !cfg.Enabled("incremental-review"), Store: adapter.LocalStore{Home: home}, Sources: cfg.ReviewSources(), Priorities: cfg.Priorities}
		listing := queue.Listing(ctx)
		for i := range listing.Reviews {
			// Browser handoffs can contain credentials. The agent needs only the round identity.
			listing.Reviews[i].URL = ""
		}
		return json.NewEncoder(os.Stdout).Encode(listing)
	case "open":
		return teamOpen(ctx, home, args[1:])
	case "result":
		return teamResult(ctx, home, args[1:])
	case "guide":
		return teamGuide(ctx, home, args[1:])
	case "cleanup":
		return teamCleanup(home, args[1:])
	default:
		return errors.New("unknown team command")
	}
}

func teamOpen(ctx context.Context, home string, args []string) error {
	flags := flag.NewFlagSet("team open", flag.ContinueOnError)
	var target team.Target
	flags.StringVar(&target.Repository, "repo", ".", "repository")
	flags.StringVar(&target.Base, "base", "", "base commit")
	flags.StringVar(&target.Head, "head", "", "head commit")
	flags.StringVar(&target.Previous, "previous", "", "previously reviewed head")
	flags.StringVar(&target.PreviousBase, "previous-base", "", "previously reviewed base")
	if err := flags.Parse(args); err != nil {
		return err
	}
	absolute, err := filepath.Abs(target.Repository)
	if err != nil {
		return err
	}
	target.Repository = absolute
	url, err := (adapter.GitReview{Home: home}).Open(ctx, target)
	if err != nil {
		return err
	}
	fmt.Println(url)
	return nil
}

func teamResult(ctx context.Context, home string, args []string) error {
	flags := flag.NewFlagSet("team result", flag.ContinueOnError)
	key := flags.String("session", "", "session ID from team list")
	generation := flags.String("generation", "", "session generation from team list")
	round := flags.Int("round", 0, "round number")
	wait := flags.Duration("wait", 0, "how long to wait for Finish")
	if err := flags.Parse(args); err != nil {
		return err
	}
	store := adapter.LocalStore{Home: home}
	if *wait <= 0 {
		receipt, err := store.Read(*key, *generation, *round)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(receipt)
	}
	ctx, cancel := context.WithTimeout(ctx, *wait)
	defer cancel()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		receipt, err := store.Read(*key, *generation, *round)
		if err == nil {
			return json.NewEncoder(os.Stdout).Encode(receipt)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("no saved Finish for this round: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

func teamGuide(ctx context.Context, home string, args []string) error {
	flags := flag.NewFlagSet("team guide", flag.ContinueOnError)
	key := flags.String("session", "", "session ID from team list")
	export := flags.Bool("export", false, "write an editable guide and the current diff to stdout")
	apply := flags.String("apply", "", "load the edited JSON from a file or - for stdin")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *key == "" || flags.NArg() != 0 || (*export && *apply != "") {
		return errors.New("use crit-team team guide --session ID [--export | --apply FILE]")
	}
	entry, found := daemon.FindAliveSession(*key)
	if !found {
		return errors.New("session is unavailable")
	}
	endpoint := entry.ConnURL() + "/api/team/guide"
	var body io.Reader
	if *export {
		endpoint += "?mode=export"
	} else if *apply != "" {
		endpoint += "?mode=apply"
		body = os.Stdin
		if *apply != "-" {
			file, err := os.Open(*apply)
			if err != nil {
				return err
			}
			defer file.Close()
			body = file
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 130 * time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	resp, err := teamaccess.Client(client, entry.CWD, entry.Port).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return errors.New("no changed hunks for a guide")
	}
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("could not create guide: %s (%s)", strings.TrimSpace(string(detail)), resp.Status)
	}
	if *export {
		_, err = io.Copy(os.Stdout, resp.Body)
		return err
	}
	fmt.Println(entry.ReviewBrowserURL("/#story"))
	return nil
}

func teamCleanup(home string, args []string) error {
	flags := flag.NewFlagSet("team cleanup", flag.ContinueOnError)
	days := flags.Int("days", 30, "keep Team receipts and snapshots for this many days")
	force := flags.Bool("force", false, "delete expired files")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *days < 1 || *days > 3650 {
		return errors.New("use crit-team team cleanup [--days DAYS] [--force]")
	}
	result, err := (adapter.LocalStore{Home: home}).Prune(time.Now().AddDate(0, 0, -*days), *force)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
