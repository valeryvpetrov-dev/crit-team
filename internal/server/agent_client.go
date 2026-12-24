package server

import (
	"encoding/json"
	"os"

	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
	"github.com/tomasz-tomczyk/crit/plugins"
)

func (s *Server) attachAgentClient() error {
	path := os.Getenv("CRIT_TEAM_AGENT_CLIENT")
	if path == "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, err := adapter.Load(home)
	if err != nil {
		return err
	}
	if !cfg.Enabled("agent-workflow") {
		return nil
	}
	assets, err := plugins.AgentClient(s.assets, path, os.Getenv("CRIT_TEAM_AGENT_DIGEST"))
	if err != nil {
		return err
	}
	s.assets = assets
	s.agentClient = true
	return nil
}

// An external agent can require a second, hook-owned receipt before navigation.
func agentReceiptMatches(key string, approved bool) bool {
	path := os.Getenv("CRIT_TEAM_AGENT_RECEIPT")
	if path == "" || key == "" {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return false
	}
	var result struct {
		Key      string `json:"session_key"`
		Approved *bool  `json:"approved"`
	}
	raw, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(raw, &result) == nil && result.Key == key && result.Approved != nil && *result.Approved == approved
}
