package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/tomasz-tomczyk/crit/internal/clicmd"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
	"github.com/tomasz-tomczyk/crit/plugins"
)

func runUpgrade(command string) func([]string) {
	return func(args []string) {
		clicmd.Exit(plugins.Upgrade(context.Background(), command, version, args, managedSkill(teamSkill)))
	}
}

// Reading this cache never contacts GitHub. Missing notices must not delay reviews.
func updateNotice(home string) func(context.Context, *team.Listing) {
	path := filepath.Join(userdirs.PluginDir(home), "available-update.json")
	return func(_ context.Context, listing *team.Listing) {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
			return
		}
		var notice team.UpdateNotice
		data, err := os.ReadFile(path)
		if err == nil && json.Unmarshal(data, &notice) == nil && notice.Current == version && notice.Version != "" {
			listing.Update = &notice
		}
	}
}
