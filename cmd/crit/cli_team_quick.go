package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/tomasz-tomczyk/crit/internal/clicmd"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
)

const quickHelp = `Usage: crit-team open [--json] [--repo PATH] [--since PREVIOUS] [BASE [HEAD]]

Print a private Guided Review URL without checking out another branch.
With no arguments, review the last commit. With a base, compare from
the common ancestor. Use local branches, fetched refs or commit IDs.

  crit-team open main
  crit-team open origin/main origin/feature
  crit-team open --since abc1234 main feature

Use --json for agent review. Print the round identity without a link and
let the agent prepare the guide with team guide --export and --apply.
Only committed changes appear here. Run crit-team review for your working tree.`

func runQuickReview(args []string) { clicmd.Exit(quickReview(args, false)) }
func runDemo(args []string)        { clicmd.Exit(quickReview(args, true)) }

func quickReview(args []string, demo bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var target team.Target
	var asJSON bool
	if demo {
		if len(args) != 0 {
			return errors.New("use crit-team demo")
		}
		target, err = adapter.Demo(ctx, home)
	} else {
		flags := flag.NewFlagSet("open", flag.ContinueOnError)
		flags.BoolVar(&asJSON, "json", false, "return round identity for an agent")
		root := flags.String("repo", ".", "repository")
		since := flags.String("since", "", "previously reviewed revision")
		if err := flags.Parse(args); err != nil {
			return err
		}
		if flags.NArg() > 2 || (*since != "" && flags.NArg() == 0) {
			return errors.New(quickHelp)
		}
		absolute, err := filepath.Abs(*root)
		if err != nil {
			return err
		}
		target, err = adapter.ResolveRange(ctx, absolute, flags.Arg(0), flags.Arg(1), *since)
	}
	if err != nil {
		return err
	}
	target.Protected = true
	review := adapter.GitReview{Home: home}
	if asJSON {
		card, err := review.OpenForAgent(ctx, target)
		if err != nil {
			return err
		}
		return writeRound(card)
	}
	url, err := review.Open(ctx, target)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(url, "view=story") {
		fmt.Fprintln(os.Stderr, "Opened the diff. Select Build guide to retry or see why there is no guide.")
	}
	fmt.Println(url)
	return nil
}

func writeRound(card team.Card) error {
	return json.NewEncoder(os.Stdout).Encode(map[string]any{
		"id": card.ID, "generation": card.Generation, "round": card.Round,
		"base": card.Base, "head": card.Head, "state": card.State,
	})
}

func printTeamHelp() {
	fmt.Fprintf(os.Stderr, `Crit Team · local code review

Start here
  crit-team setup codex                  Set up $crit-team in Codex
  crit-team setup claude                 Set up /crit-team in Claude Code
  crit-team demo                         Open a sample Guided Review
  crit-team inbox                        Start your local review queue
  crit-team review                       Review uncommitted changes
  crit-team open main                    Review your branch against main
  crit-team open origin/main origin/fix  Review a fetched branch without checkout
  crit-team review --pr 42               Review a GitHub pull request
  crit-team review --mr 17               Review a GitLab merge request
  crit-team plugins list                 Browse the local catalog
  crit-team update                       Build and install the latest stable source tag
  crit-team rollback                     Restore the previous installation
  crit-team privacy                      Inspect AI grants and plugin access
  crit-team doctor                       Check your setup

Use crit-team help COMMAND for details. Review links printed in your terminal are private.
Other commands: %s
`, strings.Join(visibleCommandNames(), ", "))
}
