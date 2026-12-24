package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tomasz-tomczyk/crit/internal/clicmd"
	"github.com/tomasz-tomczyk/crit/internal/session"
)

const agentHelp = `Usage: crit-team setup codex|claude [--check | --remove]

Install or update the Crit Team review skill for your user account.
Check or remove only the unmodified skill. No changes to project files,
agent permissions, existing /crit skills or plugins.`

//go:embed team_agent.md
var teamSkill []byte

func runAgentSetup(args []string) { clicmd.Exit(agentSetup(args)) }

// The footer identifies our installation and detects local edits on upgrade.
func managedSkill(body []byte) []byte {
	return fmt.Appendf(bytes.Clone(body), "\n<!-- crit-team managed %x -->\n", sha256.Sum256(body))
}

func agentSetup(args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return errors.New(agentHelp)
	}
	action := "install"
	if len(args) == 2 {
		if args[1] != "--check" && args[1] != "--remove" {
			return errors.New(agentHelp)
		}
		action = args[1]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root, invocation := filepath.Join(home, ".agents"), "$crit-team"
	switch args[0] {
	case "codex":
	case "claude":
		root, invocation = filepath.Join(home, ".claude"), "/crit-team"
		if custom := os.Getenv("CLAUDE_CONFIG_DIR"); custom != "" {
			root = custom
		}
	default:
		return errors.New(agentHelp)
	}
	if !filepath.IsAbs(root) {
		return errors.New("use an absolute agent configuration directory")
	}
	dir := filepath.Join(root, "skills", "crit-team")
	file := filepath.Join(dir, "SKILL.md")
	// Do not follow a link into a shared checkout or replace another skill.
	for _, p := range []string{root, filepath.Join(root, "skills"), dir, file} {
		info, err := os.Lstat(p)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return err
		}
		if (p == file && !info.Mode().IsRegular()) || (p != file && !info.IsDir()) {
			return fmt.Errorf("unexpected file or symbolic link at %s; left unchanged", p)
		}
	}
	current, err := os.ReadFile(file)
	missing := os.IsNotExist(err)
	if err != nil && !missing {
		return err
	}
	if missing && action != "install" {
		return fmt.Errorf("skill not installed at %s", file)
	}
	if !missing {
		index := bytes.LastIndex(current, []byte("\n<!-- crit-team managed "))
		if index < 0 || !bytes.Equal(current, managedSkill(current[:index])) {
			return fmt.Errorf("existing or edited skill at %s; move it aside before setup", file)
		}
	}
	next := managedSkill(teamSkill)
	switch action {
	case "--check":
		if !bytes.Equal(current, next) {
			return fmt.Errorf("skill differs from this build; run crit-team setup %s", args[0])
		}
	case "--remove":
		if err := os.Remove(file); err != nil {
			return err
		}
		fmt.Println("Removed", file)
		return nil
	default:
		if missing {
			// A folder with other resources can also belong to a user-defined skill.
			entries, err := os.ReadDir(dir)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if len(entries) > 0 {
				return fmt.Errorf("existing skill directory at %s; left unchanged", dir)
			}
		}
		if !bytes.Equal(current, next) {
			if err := session.AtomicWriteFile(file, next, 0600); err != nil {
				return err
			}
		}
	}
	fmt.Println("Ready", file)
	fmt.Printf("Start crit-team inbox in a terminal and keep it running. Open its private link locally.\nIn a new agent chat try: %s Review my changes against main\n", invocation)
	return nil
}
