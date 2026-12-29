package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/tomasz-tomczyk/crit/internal/clicmd"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
	"github.com/tomasz-tomczyk/crit/plugins"
)

func runPlugins(args []string) {
	if len(args) == 0 {
		args = []string{"list"}
	}
	clicmd.Exit(plugins.Run(args))
}

func runDoctor(args []string) { clicmd.Exit(doctor(args)) }

func doctor(args []string) error {
	if len(args) != 0 {
		return errors.New("use crit-team doctor")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	fmt.Printf("Crit Team %s · %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
	fmt.Println("Config", userdirs.ConfigFile(home))
	fmt.Println("Plugins", userdirs.PluginDir(home))
	fmt.Println("State ", userdirs.StateDir(home))
	var problems []error
	if data, err := exec.Command("git", "--version").Output(); err == nil {
		fmt.Print(string(data))
		var major, minor int
		if n, _ := fmt.Sscanf(string(data), "git version %d.%d", &major, &minor); n == 2 && (major < 2 || major == 2 && minor < 31) {
			problems = append(problems, errors.New("upgrade Git to 2.31 or newer for snapshot reviews"))
		}
	} else {
		problems = append(problems, errors.New("install Git to review commits"))
	}
	if err := exec.Command("python3", "-I", "-c", "import sys; sys.exit(sys.version_info < (3, 9))").Run(); err != nil {
		fmt.Println("Optional · install Python 3.9+ to manage plugins")
	} else {
		fmt.Println("Python · catalog available")
	}
	cfg, err := adapter.Load(home)
	if err != nil {
		return fmt.Errorf("check team.json: %w", err)
	}
	names := make([]string, 0, len(cfg.Plugins))
	for name := range cfg.Plugins {
		if active, ok := cfg.Extensions[name]; ok && !active {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		plugin := cfg.Plugins[name]
		if cfg.Extensions[name] {
			if _, ok := cfg.Extension(name); !ok {
				problems = append(problems, fmt.Errorf("%s: check provider and operations", name))
			}
			if len(plugin.Args) == 6 && (name == "ai-review" || name == "auto-review" || name == "visual-diff" || name == "agent-workflow") {
				if _, err := exec.LookPath(plugin.Args[5]); err != nil {
					problems = append(problems, fmt.Errorf("%s: unavailable executable", name))
				}
			}
		}
		if _, err := exec.LookPath(plugin.Program); err != nil {
			problems = append(problems, fmt.Errorf("%s: check the configured executable", name))
			continue
		}
		if len(plugin.Args) >= 5 && plugin.Args[0] == "-I" && plugin.Args[1] == "-X" && plugin.Args[2] == "utf8" && filepath.Base(plugin.Args[3]) == "runner.py" {
			for _, file := range []string{plugin.Args[3], filepath.Join(filepath.Dir(plugin.Args[3]), "plugin.py")} {
				if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
					problems = append(problems, fmt.Errorf("%s: missing plugin files, enable it again", name))
					break
				}
			}
			if name == "sound" && name == cfg.Sound {
				tools := []string{"pw-play", "paplay", "aplay"}
				if runtime.GOOS == "darwin" {
					tools = []string{"afplay"}
				}
				available := false
				for _, player := range tools {
					if _, err := exec.LookPath(player); err == nil {
						available = true
						break
					}
				}
				if !available {
					problems = append(problems, fmt.Errorf("sound: install one of %v", tools))
				}
			}
			if tool := map[string]string{"github": "gh", "gitlab": "glab"}[name]; tool != "" {
				if _, err := exec.LookPath(tool); err != nil {
					problems = append(problems, fmt.Errorf("%s: install %s and sign in", name, tool))
				}
			}
		}
		fmt.Printf("Plugin · %s · executable found\n", name)
	}
	for name, active := range cfg.Extensions {
		if spec, ok := plugins.Lookup(name); ok && active && spec.Browser {
			if _, err := cfg.UI(name); err != nil {
				problems = append(problems, err)
			}
		}
	}
	for _, name := range []string{"inbox", "reactions"} {
		if cfg.UIPlugins[name] == "off" {
			fmt.Println(name, "· off")
			continue
		}
		var checkErr error
		if name == "inbox" {
			_, checkErr = cfg.UI(name)
		} else {
			_, _, checkErr = cfg.ReactionPlugin()
		}
		if checkErr != nil {
			problems = append(problems, checkErr)
			continue
		}
		fmt.Println(name, "· available")
	}
	if cfg.UIPlugins["inbox"] != "off" {
		fmt.Printf("Inbox · port %d · %d sources\n", cfg.Port, len(cfg.Sources))
	}
	fmt.Println("No plugins or remote connections were started.")
	return errors.Join(problems...)
}
