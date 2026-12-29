package adapter

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
	"github.com/tomasz-tomczyk/crit/plugins"
)

const DefaultPort = 47642

type Config struct {
	Extensions    map[string]bool `json:"extensions,omitempty"`
	Minimal       bool            `json:"minimal,omitempty"`
	root          string
	reviewID      *string
	Port          int                `json:"inbox_port,omitempty"`
	Refresh       int                `json:"refresh_seconds,omitempty"`
	Notifications bool               `json:"browser_notifications,omitempty"`
	Priorities    map[string]int     `json:"priorities,omitempty"`
	Sources       []string           `json:"sources,omitempty"`
	UIPlugins     map[string]string  `json:"ui_plugins,omitempty"`
	Sound         string             `json:"sound,omitempty"`
	Notifier      string             `json:"notifier,omitempty"`
	Story         string             `json:"story_generator,omitempty"`
	Reactions     map[string]string  `json:"reactions,omitempty"`
	Plugins       map[string]Command `json:"plugins,omitempty"`
}

func Load(home string) (Config, error) {
	cfg := Config{Port: DefaultPort, Refresh: 30, UIPlugins: map[string]string{}}
	configRoot := userdirs.PluginDir(home)
	if configRoot == "" {
		configRoot = userdirs.LegacyDir(home)
	}
	cfg.root = configRoot
	data, err := os.ReadFile(filepath.Join(configRoot, "team.json"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("team.json: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Config{}, errors.New("team.json must contain one JSON object")
	}
	if cfg.Minimal {
		return Config{root: configRoot, Minimal: true, Port: cfg.Port, Refresh: cfg.Refresh, UIPlugins: map[string]string{"inbox": "off", "reactions": "off"}}, nil
	}
	for name, cmd := range cfg.Plugins {
		cmd.policyRoot, cmd.policyName = configRoot, name
		cfg.Plugins[name] = cmd
	}
	return cfg, cfg.validate()
}

func (c Config) validate() error {
	if c.Port < 1 || c.Port > 65535 || c.Refresh < 2 || c.Refresh > 600 {
		return errors.New("invalid Inbox port or refresh interval in team.json")
	}
	for key, priority := range c.Priorities {
		if key == "" || priority < 0 || priority > 3 {
			return errors.New("priorities in team.json must be between 0 and 3")
		}
	}
	if c.Sound != "" && c.Sound != "off" && !slices.Contains(c.Plugins[c.Sound].Operations, team.Notify) {
		return errors.New("sound must provide events.notify")
	}
	if c.Sound != "" && c.Sound != "off" && c.Sound == c.Notifier {
		return errors.New("use separate sound and notifier plugins")
	}
	for name, revision := range c.UIPlugins {
		_, err := hex.DecodeString(revision)
		spec, _ := plugins.Lookup(name)
		if (name != "inbox" && name != "reactions" && !spec.Browser) || (revision != "off" && (len(revision) != 64 || err != nil)) {
			return fmt.Errorf("invalid UI plugin %q", name)
		}
	}
	if err := validateReactions(c.Reactions); err != nil {
		return err
	}
	for name, plugin := range c.Plugins {
		if !team.ValidID(name) {
			return errors.New("invalid plugin name in team.json")
		}
		if _, extension := c.Extensions[name]; extension {
			continue
		} // Optional providers are checked on use.
		if err := plugin.validate(); err != nil {
			return fmt.Errorf("plugin %s: %w", name, err)
		}
	}
	for _, name := range c.Sources {
		if !slices.Contains(c.Plugins[name].Operations, team.ListReviews) || !slices.Contains(c.Plugins[name].Operations, team.OpenReview) {
			return fmt.Errorf("source %q must provide reviews.list and reviews.open", name)
		}
	}
	if c.Notifier != "" && !slices.Contains(c.Plugins[c.Notifier].Operations, team.Notify) {
		return errors.New("notifier must provide events.notify")
	}
	if c.Story != "" && !slices.Contains(c.Plugins[c.Story].Operations, team.BuildStory) {
		return errors.New("story generator must provide story.build")
	}
	return nil
}

func (c Config) ReviewSources() []team.Source {
	var result []team.Source
	for _, name := range c.Sources {
		result = append(result, team.Source{Name: name, Plugin: c.Plugins[name], IncludeScope: c.Plugins[name].IncludeScope, QueueHints: c.Plugins[name].QueueHints})
	}
	return result
}

func validateReactions(labels map[string]string) error {
	if len(labels) > 24 {
		return errors.New("too many reactions")
	}
	for emoji, label := range labels {
		if emoji == "" || utf8.RuneCountInString(emoji) > 8 || label == "" || utf8.RuneCountInString(label) > 80 {
			return errors.New("invalid reaction in team.json")
		}
	}
	return nil
}

// CommandPermissions reports unknown access for unrecognized launchers.
func (c Config) CommandPermissions(name string) plugins.Permissions {
	return c.Plugins[name].permissions()
}

func (cmd Command) permissions() plugins.Permissions {
	python, err := exec.LookPath("python3")
	current, e := os.Stat(python)
	installed, f := os.Stat(cmd.Program)
	if err != nil || e != nil || f != nil || !os.SameFile(current, installed) {
		return plugins.Permissions{Origin: "unknown"}
	}
	return plugins.ConfiguredCommandPermissions(cmd.policyRoot, cmd.policyName, cmd.Args)
}

func (c Config) SequenceRevision() (bool, string, error) {
	var view struct {
		Embed    bool
		Sequence string
	}
	raw, err := os.ReadFile(filepath.Join(c.root, "inbox-view.json"))
	if errors.Is(err, os.ErrNotExist) || c.Minimal {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return false, "", fmt.Errorf("inbox-view.json: %w", err)
	}
	return view.Embed, view.Sequence, nil
}

func (c Config) InboxView() (bool, []byte, error) {
	embed, revision, err := c.SequenceRevision()
	if err != nil || !embed || !c.Enabled("review-sequence") {
		return embed, nil, err
	}
	assets, err := plugins.UI(c.root, "review-sequence", revision)
	return true, assets["plugin.js"], err
}

func (c Config) UI(name string) (map[string][]byte, error) {
	return plugins.UI(c.root, name, c.UIPlugins[name])
}

func (c Config) ReactionPlugin() (map[string]string, []byte, error) {
	files, err := c.UI("reactions")
	if err != nil {
		return nil, nil, err
	}
	labels := c.Reactions
	if labels == nil {
		if err := json.Unmarshal(files["defaults.json"], &labels); err != nil || labels == nil {
			return nil, nil, errors.New("invalid reaction defaults")
		}
	}
	if err := validateReactions(labels); err != nil {
		return nil, nil, err
	}
	return labels, files["reactions.js"], nil
}
