package adapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

const DefaultPort = 47642

type Config struct {
	Port          int                `json:"inbox_port,omitempty"`
	Refresh       int                `json:"refresh_seconds,omitempty"`
	Notifications bool               `json:"browser_notifications,omitempty"`
	Priorities    map[string]int     `json:"priorities,omitempty"`
	Sources       []string           `json:"sources,omitempty"`
	Notifier      string             `json:"notifier,omitempty"`
	Story         string             `json:"story_generator,omitempty"`
	Reactions     map[string]string  `json:"reactions,omitempty"`
	Plugins       map[string]Command `json:"plugins,omitempty"`
}

func Load(home string) (Config, error) {
	cfg := Config{Port: DefaultPort, Refresh: 30, Reactions: DefaultReactions()}
	configRoot := userdirs.ConfigDir(home)
	if configRoot == "" {
		configRoot = userdirs.LegacyDir(home)
	}
	data, err := os.ReadFile(filepath.Join(configRoot, "team.json"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	cfg.Reactions = nil
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("team.json: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Config{}, errors.New("team.json must contain one JSON object")
	}
	if cfg.Reactions == nil {
		cfg.Reactions = DefaultReactions()
	}
	return cfg, cfg.validate()
}

func DefaultReactions() map[string]string {
	return map[string]string{
		"👍":  "Helpful feedback",
		"👎":  "Please verify",
		"❓":  "Explain further",
		"🔍":  "Check the code",
		"✍️": "Revise the wording",
		"🔄":  "Suggest alternatives",
		"🧪":  "Cover with tests",
		"🚫":  "Out of scope",
	}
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
	if len(c.Reactions) > 24 {
		return errors.New("too many reactions")
	}
	for emoji, label := range c.Reactions {
		if emoji == "" || utf8.RuneCountInString(emoji) > 8 || label == "" || utf8.RuneCountInString(label) > 80 {
			return errors.New("invalid reaction in team.json")
		}
	}
	for name, plugin := range c.Plugins {
		if !team.ValidID(name) {
			return errors.New("invalid plugin name in team.json")
		}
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
		result = append(result, team.Source{Name: name, Plugin: c.Plugins[name], IncludeScope: c.Plugins[name].IncludeScope})
	}
	return result
}
