package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/clicmd"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
)

const workflowHelp = `Usage: crit-team workflow start --session ID
       crit-team workflow launch ARGS...
       crit-team workflow pause|resume|status|wait KEY [--wait 45s]

Pause suspends agent waiting. The review stays available. A saved Finish
always wins. Waiting never approves, publishes or reopens changed code.`

func runWorkflow(args []string) { clicmd.Exit(workflow(context.Background(), args)) }
func runAnalytics(args []string) {
	if len(args) != 0 {
		clicmd.Exit(errors.New("usage: crit-team analytics"))
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		clicmd.Exit(err)
		return
	}
	cfg, err := adapter.Load(home)
	if err != nil {
		clicmd.Exit(err)
		return
	}
	cmd, ok := cfg.Extension("review-analytics")
	if !ok {
		clicmd.Exit(errors.New("enable review-analytics first"))
		return
	}
	if err := adapter.RecordRecentVerdicts(context.Background(), home, cmd); err != nil {
		clicmd.Exit(err)
		return
	}
	var result json.RawMessage
	if err := cmd.Call(context.Background(), "activity.report", struct{}{}, &result); err != nil {
		clicmd.Exit(err)
		return
	}
	clicmd.Exit(json.NewEncoder(os.Stdout).Encode(result))
}

type workflowIdentity struct {
	ID         string `json:"id"`
	Generation string `json:"generation"`
	Round      int    `json:"round"`
	Base       string `json:"base"`
	Head       string `json:"head"`
}

func identityFor(c team.Card) workflowIdentity {
	return workflowIdentity{c.ID, c.Generation, c.Round, c.Base, c.Head}
}

type bookmark struct {
	Identity workflowIdentity `json:"identity"`
	Key      string           `json:"key"`
	Status   string           `json:"status"`
}

func workflow(ctx context.Context, args []string) error {
	if len(args) < 2 {
		return errors.New(workflowHelp)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, err := adapter.Load(home)
	if err != nil {
		return err
	}
	cmd, ok := cfg.Extension("agent-workflow")
	if !ok {
		return errors.New("enable agent-workflow first")
	}
	if args[0] == "launch" {
		// Only an explicit local CLI invocation can run a launcher. Never interpret
		// plugin output, remote metadata or a browser request as a command.
		if len(cmd.Args) != 6 || filepath.Base(cmd.Args[3]) != "runner.py" || !filepath.IsAbs(cmd.Args[5]) {
			return errors.New("install agent-workflow with an absolute launcher path")
		}
		launcher := exec.CommandContext(ctx, cmd.Args[5], args[1:]...)
		launcher.Stdin, launcher.Stdout, launcher.Stderr = os.Stdin, os.Stdout, os.Stderr
		return launcher.Run()
	}
	live := adapter.GitReview{Home: home}
	store := adapter.LocalStore{Home: home}
	var b bookmark
	invoke := func(action string) error {
		input := map[string]any{"action": action, "identity": b.Identity, "key": b.Key}
		var next bookmark
		if err := cmd.Call(ctx, "workflow.run", input, &next); err != nil {
			return err
		}
		if (b.Identity.ID != "" && next.Identity != b.Identity) || (b.Key != "" && next.Key != b.Key) || next.Identity.ID == "" || next.Key == "" {
			return errors.New("workflow identity changed")
		}
		b = next
		return nil
	}
	output := json.NewEncoder(os.Stdout)
	action := args[0]
	if action == "start" {
		if len(args) != 3 || args[1] != "--session" {
			return errors.New(workflowHelp)
		}
		card, err := live.Current(ctx, args[2])
		if err != nil {
			return err
		}
		if card.State != "open" {
			return errors.New("already finished")
		}
		b.Identity = identityFor(card)
		if err := invoke("start"); err != nil {
			return err
		}
		return output.Encode(b)
	}
	if action != "wait" && action != "pause" && action != "resume" && action != "status" {
		return errors.New(workflowHelp)
	}
	flags := flag.NewFlagSet("workflow", flag.ContinueOnError)
	wait := flags.Duration("wait", 45*time.Second, "maximum wait")
	if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 || *wait < 0 || (action != "wait" && len(args) != 2) {
		return errors.New(workflowHelp)
	}
	b.Key = args[1]
	if err := invoke("read"); err != nil {
		return err
	}
	id := b.Identity
	deadline := time.Now().Add(*wait)
	for {
		receipt, err := store.Read(id.ID, id.Generation, id.Round)
		if err == nil {
			if receipt.Base != id.Base || receipt.Head != id.Head {
				return errors.New("range changed")
			}
			b.Status = "finished"
			return output.Encode(struct {
				bookmark
				Receipt team.Completion `json:"receipt"`
			}{b, receipt})
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if action == "status" || action == "wait" && b.Status == "paused" {
			return output.Encode(b)
		}
		card, err := live.Current(ctx, id.ID)
		if err != nil || identityFor(card) != id {
			if _, readErr := store.Read(id.ID, id.Generation, id.Round); readErr == nil {
				continue
			}
			return fmt.Errorf("round unavailable or changed; bookmark kept")
		}
		if action == "pause" || action == "resume" {
			if err := invoke(action); err != nil {
				return err
			}
			action = "status"
			continue
		}
		if time.Now().After(deadline) {
			return output.Encode(b)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(time.Second, time.Until(deadline))):
		}
		if err := invoke("read"); err != nil {
			return err
		}
	}
}
