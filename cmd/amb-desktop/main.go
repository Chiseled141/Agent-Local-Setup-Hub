package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/memory"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/pool"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/web"
)

//go:embed appicon.png
var appIconPNG []byte

func main() {
	adapter := platform.New()
	secrets := platform.NewSecretStore()

	cfgDir, err := adapter.ConfigDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "amb-desktop: resolve config dir: %v\n", err)
		os.Exit(1)
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "amb-desktop: load config: %v\n", err)
		cfg = registry.Default()
	}

	auditPath, _ := adapter.AuditLogPath()
	memPath, _ := adapter.MemoryPath()

	auditLog := audit.New(auditPath)
	memStore := memory.New(memPath)
	toolPool := pool.New(cfg, adapter, secrets, auditLog, memStore)
	watchCtx, watchCancel := context.WithCancel(context.Background())
	go pool.WatchConfig(watchCtx, cfgDir, toolPool, time.Second, nil)

	desktopHandler := web.NewDesktopHandler(adapter, toolPool, auditLog)

	err = wails.Run(&options.App{
		Title:            "Agent Hub",
		Width:            1120,
		Height:           760,
		MinWidth:         780,
		MinHeight:        540,
		BackgroundColour: &options.RGBA{R: 250, G: 250, B: 249, A: 1},
		AssetServer: &assetserver.Options{
			Assets:  web.Assets,
			Handler: desktopHandler,
		},
		OnStartup: func(_ context.Context) {
			setPlatformAppIcon(appIconPNG)
		},
		OnShutdown: func(_ context.Context) {
			watchCancel()
			_ = toolPool.Close()
		},
		Mac: &mac.Options{
			TitleBar:             mac.TitleBarHiddenInset(),
			Appearance:           mac.DefaultAppearance,
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			About: &mac.AboutInfo{
				Title:   "Agent Hub",
				Message: "Local setup hub for Claude Code, Codex CLI, Gemini CLI, OpenCode, and Hermes Agent.",
				Icon:    appIconPNG,
			},
		},
		Linux: &linux.Options{
			Icon:        appIconPNG,
			ProgramName: "Agent Hub",
		},
		Windows: &windows.Options{
			Theme: windows.SystemDefault,
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "amb-desktop: %v\n", err)
		os.Exit(1)
	}
}
