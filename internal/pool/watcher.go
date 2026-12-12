package pool

import (
	"context"
	"crypto/sha256"
	"os"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

// WatchConfig polls config.yaml in cfgDir at interval and invokes toolPool.Reload(cfg)
// whenever the file changes on disk. Corrupt edits invoke onReload(nil, err) without
// disrupting the active tool pool.
func WatchConfig(
	ctx context.Context,
	cfgDir string,
	toolPool *Pool,
	interval time.Duration,
	onReload func(*registry.Config, error),
) {
	if interval <= 0 {
		interval = time.Second
	}
	cfgPath := registry.ConfigPath(cfgDir)
	lastExists, lastHash := fileSHA256(cfgPath)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			exists, hash := fileSHA256(cfgPath)
			if exists == lastExists && (!exists || hash == lastHash) {
				continue
			}
			lastExists, lastHash = exists, hash

			cfg, err := registry.Load(cfgDir)
			if err != nil {
				if onReload != nil {
					onReload(nil, err)
				}
				continue
			}
			if toolPool != nil {
				toolPool.Reload(cfg)
			}
			if onReload != nil {
				onReload(cfg, nil)
			}
		}
	}
}

func fileSHA256(path string) (bool, [32]byte) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, [32]byte{}
	}
	return true, sha256.Sum256(data)
}
