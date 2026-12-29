package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/tomasz-tomczyk/crit/internal/clicmd"
	"github.com/tomasz-tomczyk/crit/internal/config"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
	"github.com/tomasz-tomczyk/crit/plugins"
)

const privacyHelp = `Usage: crit-team privacy [--repo PATH]
       crit-team privacy ai off|on
       crit-team privacy allow PATH [--background]
       crit-team privacy deny PATH
       crit-team privacy isolate PLUGIN on|off

Only approved repositories can use AI providers, custom Story generators or agent_cmd. Allowing a
repository again without --background removes its background grant.
Global off overrides all grants. AI settings do not govern external agents
or independent programs. Inspect a plugin before enabling it.`

func runPrivacy(args []string) { clicmd.Exit(privacy(args)) }

func privacy(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, err := adapter.Load(home)
	if err != nil {
		return errors.New("check team.json before inspecting plugin access")
	}
	repo := "."
	action, value := "", ""
	background := false
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "--repo":
		repo = args[1]
	case len(args) == 2 && args[0] == "ai":
		action, value = "ai", args[1]
	case len(args) == 2 && (args[0] == "allow" || args[0] == "deny"), len(args) == 3 && args[0] == "allow" && args[2] == "--background":
		action, value, repo = args[0], args[1], args[1]
		background = len(args) == 3
	case len(args) == 3 && args[0] == "isolate" && (args[2] == "on" || args[2] == "off"):
		action, value = "isolate", args[1]
		if args[2] == "off" {
			action = "unrestrict"
		}
	default:
		return errors.New(privacyHelp)
	}
	if action != "" {
		if err := cfg.ChangePrivacy(action, value, background); err != nil {
			return err
		}
	}
	p, err := cfg.Privacy()
	if err != nil {
		return err
	}
	key, err := adapter.RepositoryID(repo)
	if err != nil && len(args) > 0 && args[0] == "--repo" {
		return err
	}
	mode := p.Access(key)
	if action != "" {
		if action == "isolate" && !adapter.SandboxAvailable() {
			return errors.New("isolation required and saved. This host cannot run the plugin in isolation")
		}
		fmt.Println("Saved. Already running programs and earlier Crit versions keep their previous permissions.")
	}
	global := "selected repositories only"
	if p.Disabled() {
		global = "off"
	}
	fmt.Printf("AI and custom generators · %s\n", global)
	if os.Getenv("CRIT_TEAM_AI") != "" {
		fmt.Println("CRIT_TEAM_AI overrides saved grants in this process.")
	}
	count := 0
	for _, grant := range p.Repositories {
		if grant == "background" {
			count++
		}
	}
	fmt.Printf("Saved grants · %d repositories, %d with background access\n", len(p.Repositories), count)
	if err == nil {
		fmt.Printf("Repository %s · AI access %s\n", key[:12], mode)
	} else {
		fmt.Println("Outside Git · use --repo PATH to check an individual repository")
	}
	ai := cfg.Enabled("ai-review") || cfg.Enabled("auto-review")
	fmt.Printf("ai-review · %s   auto-review · %s   review-preloader · %s\n", switchLabel(cfg.Enabled("ai-review")), switchLabel(cfg.Enabled("auto-review")), switchLabel(cfg.Enabled("review-preloader")))
	if mode == "background" && ai && cfg.Enabled("review-preloader") && cfg.Story == "" {
		fmt.Println("Background AI allowed · incoming visible diffs can reach the provider before opening.")
	} else {
		fmt.Println("Background AI inactive for this repository.")
	}
	if ai {
		fmt.Println("AI providers receive visible changes and commit context. The executable determines the destination.")
	}
	if globalCfg, _, err := config.LoadConfigFile(config.GlobalConfigPath()); err == nil && globalCfg.AgentCmd != "" {
		fmt.Printf("agent_cmd · configured · access %s · on request, code context and comments. The program determines the destination.\n", switchLabel(mode != "off"))
	}
	if cfg.Story != "" {
		fmt.Printf("Story generator %s · visible diff on request · access %s\n", cfg.Story, switchLabel(mode != "off" || (cfg.Story == "file-guide" && cfg.CommandPermissions(cfg.Story).Origin == "bundled")))
	}
	if cfg.Minimal {
		fmt.Println("Minimal profile · optional plugins are paused.")
	}
	root := userdirs.PluginDir(home)
	if root == "" {
		root = userdirs.LegacyDir(home)
	}
	fmt.Println("\nPlugin access declarations · executable code may do more unless isolated")
	var lines []string
	describe := func(name, kind string, access plugins.Permissions) {
		labels := []string{}
		for _, id := range access.Access {
			labels = append(labels, plugins.PermissionLabel(id))
		}
		if !access.Declared {
			labels = []string{"undeclared access, inspect manually"}
		}
		if kind == "command" && p.Isolate[name] {
			kind += " (isolation required)"
		}
		lines = append(lines, fmt.Sprintf("  %s · %s · %s · %s", name, kind, strings.Join(labels, ", "), access.Origin))
	}
	for name := range cfg.Plugins {
		if enabled, set := cfg.Extensions[name]; set && !enabled {
			continue
		}
		if !cfg.Enabled(name) && !slices.Contains(cfg.Sources, name) && cfg.Notifier != name && cfg.Sound != name && cfg.Story != name {
			continue
		}
		access := cfg.CommandPermissions(name)
		describe(name, "command", access)
		args := cfg.Plugins[name].Args
		if access.Origin == "bundled" && len(args) > 5 {
			switch name {
			case "ai-review", "auto-review", "visual-diff":
				lines = append(lines, fmt.Sprintf("  %s · provider %q · destination set by provider", name, filepath.Base(args[5])))
			case "github":
				lines = append(lines, "  github · github.com via gh")
			case "gitlab", "forgejo":
				origin := args[5]
				if name == "gitlab" {
					origin = "https://" + origin
				}
				if u, err := url.Parse(origin); err == nil && u.Host != "" && u.User == nil {
					lines = append(lines, fmt.Sprintf("  %s · origin %q", name, u.Scheme+"://"+u.Host))
				}
			}
		}
	}
	for _, name := range plugins.ExtensionNames() {
		spec, _ := plugins.Lookup(name)
		if !cfg.Enabled(name) {
			continue
		}
		if spec.Default && !cfg.Extensions[name] && len(spec.Operations) > 0 {
			describe(name, "command", plugins.BundledPermissions(name))
		}
		if spec.Browser {
			revision := cfg.UIPlugins[name]
			if name == "review-sequence" {
				embed, selected, err := cfg.SequenceRevision()
				if err != nil {
					return errors.New("check inbox-view.json before inspecting plugin access")
				}
				if !embed {
					continue
				}
				revision = selected
			}
			describe(name, "browser", plugins.ConfiguredUIPermissions(root, name, revision))
		}
	}
	for _, name := range []string{"inbox", "reactions"} {
		if cfg.UIPlugins[name] != "off" {
			describe(name, "browser", plugins.ConfiguredUIPermissions(root, name, cfg.UIPlugins[name]))
		}
	}
	if cfg.Enabled("review-estimator") && !cfg.Enabled("review-analytics") {
		describe("review-analytics", "browser", plugins.BundledPermissions("review-analytics"))
	}
	sort.Strings(lines)
	for _, line := range lines {
		fmt.Println(line)
	}
	if len(p.Isolate) > 0 {
		fmt.Println("System isolation available ·", switchLabel(adapter.SandboxAvailable()))
	}
	fmt.Println("Review links contain private access keys. Agents and standalone programs have their own data policies.")
	return nil
}

func switchLabel(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
