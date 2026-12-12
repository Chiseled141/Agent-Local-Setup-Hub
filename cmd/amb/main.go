package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/doctor"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/installer"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/memory"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/permissions"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/plugins"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/pool"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/projects"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/rules"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/supervision"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/web"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	adapter := platform.New()
	secrets := platform.NewSecretStore()

	var err error
	switch os.Args[1] {
	case "serve":
		err = runServe(adapter, secrets, os.Args[2:], false)
	case "ui":
		err = runServe(adapter, secrets, os.Args[2:], true)
	case "init":
		err = runInit(adapter)
	case "install":
		err = runInstall(adapter, os.Args[2:])
	case "uninstall":
		err = runUninstall(adapter, os.Args[2:])
	case "doctor":
		err = runDoctor(adapter, os.Args[2:])
	case "rules":
		err = runRules(adapter, os.Args[2:])
	case "env":
		err = runEnv(adapter, os.Args[2:])
	case "secret":
		err = runSecret(secrets, os.Args[2:])
	case "plugin", "plugins":
		err = runPlugin(adapter, secrets, os.Args[2:])
	case "project", "projects":
		err = runProject(adapter, secrets, os.Args[2:])
	case "approve", "approvals":
		err = runApprove(adapter, os.Args[2:])
	case "export":
		err = runExport(adapter, os.Args[2:])
	case "import":
		err = runImport(adapter, os.Args[2:])
	case "version", "--version", "-v":
		fmt.Printf("amb %s\n", pool.Version)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`amb — Local setup hub for Claude Code, Codex CLI, Gemini CLI, OpenCode, and Hermes Agent

Usage:
  amb serve [--http] [--host 127.0.0.1] [--port 4317]   Run the MCP server (stdio by default, or localhost HTTP)
  amb serve --student-socket PATH --student-thread UUID  Let this mentor supervise one running Codex CLI thread
  amb ui [--host 127.0.0.1] [--port 4317]               Launch the localhost settings web UI
  amb init                                              Create a starter config.yaml in your OS config folder
  amb install [--dry-run] [--all] [--agents ...]        Register amb in Claude, Codex, Gemini, OpenCode, and Hermes
  amb uninstall [--dry-run] [--agents ...]              Remove amb from agent configs without overwriting others
  amb doctor [--json]                                   Check config, detected agents, wrappers, and audit log
  amb rules <sync|remove> [--dry-run]                   Sync shared preferences into agent rules files (no symlinks)
  amb env [--json]                                      Scan and display this machine's environment map
  amb secret <set|check|delete> <KEY> [VALUE]           Manage secrets in your OS keychain
  amb plugin <list|add|enable|disable|remove|init>      Manage reversible plugin bundles
  amb plugin index <list|add|remove|refresh>            Manage custom plugin indexes
  amb project <list|create|capture|use|delete> [args]   Manage per-project tools, plugins, skills & rules
  amb approve <list|grant|deny> [id]                    Review or grant single-use host approvals
  amb export [--out file.yaml] [--include-memory]       Export portable config (never includes secrets/tokens)
  amb import <file.yaml>                                Import portable config into this computer
  amb version                                           Print amb version
`)
}

func runInit(adapter platform.Adapter) error {
	cfgDir, err := adapter.ConfigDir()
	if err != nil {
		return err
	}
	cfgPath := registry.ConfigPath(cfgDir)
	if _, err := os.Stat(cfgPath); err == nil {
		fmt.Printf("Config already exists at %s\n", cfgPath)
		return nil
	}
	cfg := registry.Default()
	if err := registry.Save(cfgDir, cfg); err != nil {
		return err
	}
	fmt.Printf("Created starter config at %s\n", cfgPath)
	return nil
}

func runServe(adapter platform.Adapter, secrets platform.SecretStore, args []string, forceHTTP bool) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	useHTTP := fs.Bool("http", forceHTTP, "serve Streamable HTTP + localhost settings page instead of stdio")
	host := fs.String("host", "", "localhost bind host (default 127.0.0.1)")
	port := fs.Int("port", 0, "localhost bind port (default 4317)")
	socket := fs.String("student-socket", "", "existing local Codex app-server socket")
	thread := fs.String("student-thread", "", "student thread UUID to supervise")
	_ = fs.Parse(args)

	cfgDir, err := adapter.ConfigDir()
	if err != nil {
		return err
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return err
	}
	auditPath, _ := adapter.AuditLogPath()
	memPath, _ := adapter.MemoryPath()

	auditLog := audit.New(auditPath)
	memStore := memory.New(memPath)

	toolPool := pool.New(cfg, adapter, secrets, auditLog, memStore)
	defer toolPool.Close()

	mcpSrv := pool.NewMCPServer(toolPool)
	if *socket != "" || *thread != "" {
		if err := supervision.Register(mcpSrv, *socket, *thread); err != nil {
			return err
		}
	} else {
		supervision.RegisterSelected(mcpSrv, cfgDir)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startWatcher := func() {
		go pool.WatchConfig(ctx, cfgDir, toolPool, time.Second, func(_ *registry.Config, reloadErr error) {
			if reloadErr != nil {
				fmt.Fprintf(os.Stderr, "amb config reload warning: %v\n", reloadErr)
			}
		})
	}

	if !*useHTTP {
		startWatcher()
		return mcpSrv.Run(ctx, &mcp.StdioTransport{})
	}

	bindHost := cfg.HTTP.Host
	if *host != "" {
		bindHost = *host
	}
	if err := web.ValidateLoopbackHost(bindHost); err != nil {
		return err
	}
	bindPort := cfg.HTTP.Port
	if *port != 0 {
		bindPort = *port
	}

	token, err := registry.EnsureHTTPToken(cfg)
	if err != nil {
		return err
	}
	_ = registry.Save(cfgDir, cfg)

	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return mcpSrv
	}, nil)
	handler := web.NewHandler(adapter, toolPool, auditLog, token, mcpHandler)

	addr := fmt.Sprintf("%s:%d", bindHost, bindPort)
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	fmt.Fprintf(os.Stderr, "amb listening on http://%s\n", addr)
	fmt.Fprintf(os.Stderr, "MCP endpoint: http://%s/mcp\n", addr)
	fmt.Fprintf(os.Stderr, "Bearer token: %s\n", token)

	startWatcher()

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func runInstall(adapter platform.Adapter, args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "preview changes without writing files")
	includeAll := fs.Bool("all", false, "register in all supported agents even if not detected")
	preferCLI := fs.Bool("prefer-cli", true, "use official '<agent> mcp add' command when available")
	agentsCSV := fs.String("agents", "", "comma-separated list of agents (claude,codex,gemini,opencode,hermes)")
	syncRules := fs.Bool("sync-rules", false, "also sync shared preferences into agent rules files")
	_ = fs.Parse(args)

	opts := installer.Options{
		DryRun:     *dryRun,
		IncludeAll: *includeAll,
		PreferCLI:  *preferCLI,
		Agents:     splitCSV(*agentsCSV),
	}

	results, err := installer.Install(adapter, opts)
	if err != nil {
		return err
	}
	for _, r := range results {
		fmt.Printf("[%s] %s (%s) — %s\n", r.Agent, r.Action, r.Method, r.Message)
		if r.BackupPath != "" {
			fmt.Printf("  backup: %s\n", r.BackupPath)
		}
	}

	if *syncRules {
		cfgDir, _ := adapter.ConfigDir()
		cfg, err := registry.Load(cfgDir)
		if err != nil {
			return err
		}
		rRes, err := rules.Sync(adapter, cfg.Rules, *dryRun)
		if err != nil {
			return err
		}
		for _, rr := range rRes {
			fmt.Printf("[rules:%s] %s (%s)\n", rr.Agent, rr.Action, rr.Path)
		}
	}
	return nil
}

func runUninstall(adapter platform.Adapter, args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "preview changes without writing files")
	preferCLI := fs.Bool("prefer-cli", true, "use official '<agent> mcp remove' command when available")
	agentsCSV := fs.String("agents", "", "comma-separated list of agents (claude,codex,gemini,opencode,hermes)")
	removeRules := fs.Bool("remove-rules", false, "also remove managed amb rules blocks")
	_ = fs.Parse(args)

	results, err := installer.Uninstall(adapter, installer.Options{
		DryRun:    *dryRun,
		PreferCLI: *preferCLI,
		Agents:    splitCSV(*agentsCSV),
	})
	if err != nil {
		return err
	}
	for _, r := range results {
		fmt.Printf("[%s] %s (%s)\n", r.Agent, r.Action, r.ConfigPath)
		if r.BackupPath != "" {
			fmt.Printf("  backup: %s\n", r.BackupPath)
		}
	}

	if *removeRules {
		rRes, err := rules.Remove(adapter, splitCSV(*agentsCSV), *dryRun)
		if err != nil {
			return err
		}
		for _, rr := range rRes {
			fmt.Printf("[rules:%s] %s (%s)\n", rr.Agent, rr.Action, rr.Path)
		}
	}
	return nil
}

func runDoctor(adapter platform.Adapter, args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	rep := doctor.Run(adapter)
	if *asJSON {
		return printJSON(rep)
	}
	fmt.Printf("amb doctor (%s)\n", rep.OS)
	for _, c := range rep.Checks {
		fmt.Printf("  [%-4s] %-24s %s\n", strings.ToUpper(c.Status), c.Name, c.Message)
	}
	return nil
}

func runRules(adapter platform.Adapter, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: amb rules <sync|remove> [--dry-run]")
	}
	sub := args[0]
	fs := flag.NewFlagSet("rules", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "preview changes without writing files")
	_ = fs.Parse(args[1:])

	cfgDir, err := adapter.ConfigDir()
	if err != nil {
		return err
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return err
	}

	var results []rules.SyncResult
	switch sub {
	case "sync":
		results, err = rules.Sync(adapter, cfg.Rules, *dryRun)
	case "remove":
		results, err = rules.Remove(adapter, cfg.Rules.Targets, *dryRun)
	default:
		return fmt.Errorf("unknown rules subcommand %q (expected sync or remove)", sub)
	}
	if err != nil {
		return err
	}
	for _, r := range results {
		fmt.Printf("[%s] %s — %s\n", r.Agent, r.Action, r.Path)
	}
	return nil
}

func runEnv(adapter platform.Adapter, args []string) error {
	fs := flag.NewFlagSet("env", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	rep, err := adapter.ScanEnvironment()
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(rep)
	}
	fmt.Printf("OS: %s/%s | Host: %s\n", rep.OS, rep.Arch, rep.Hostname)
	fmt.Printf("Config: %s\n", rep.ConfigDir)
	for cat, items := range rep.Categories {
		if len(items) == 0 {
			continue
		}
		fmt.Printf("  %-12s %s\n", cat+":", strings.Join(items, ", "))
	}
	return nil
}

func runSecret(store platform.SecretStore, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: amb secret <set|check|delete> <KEY> [VALUE]")
	}
	sub, key := args[0], args[1]
	switch sub {
	case "set":
		if len(args) < 3 {
			return fmt.Errorf("usage: amb secret set <KEY> <VALUE>")
		}
		if err := store.Set(key, args[2]); err != nil {
			return err
		}
		fmt.Printf("Stored secret %q in OS keychain (reference as ${secret:%s} in config.yaml)\n", key, key)
		return nil
	case "check":
		if _, err := store.Get(key); err != nil {
			return err
		}
		fmt.Printf("Secret %q is present in OS keychain\n", key)
		return nil
	case "delete":
		if err := store.Delete(key); err != nil {
			return err
		}
		fmt.Printf("Deleted secret %q from OS keychain\n", key)
		return nil
	default:
		return fmt.Errorf("unknown secret subcommand %q", sub)
	}
}

func runPlugin(adapter platform.Adapter, secrets platform.SecretStore, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: amb plugin <list|add|enable|disable|remove|init|index> [args]")
	}
	sub := args[0]
	rest := args[1:]

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch sub {
	case "list":
		fs := flag.NewFlagSet("plugin list", flag.ExitOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(rest)

		mgr := plugins.NewManager(adapter, nil)
		list, err := mgr.ListInstalled()
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(list)
		}
		if len(list) == 0 {
			fmt.Println("No plugin bundles installed yet. Run 'amb plugin add <path|github:owner/repo|url|id>' or 'amb plugin init <dir>'.")
			return nil
		}
		for _, pl := range list {
			stateLabel := "disabled"
			if pl.Enabled {
				stateLabel = "enabled"
			}
			ver := pl.Manifest.PluginVersion
			if ver == "" {
				ver = "1"
			}
			fmt.Printf("%-20s [%-8s] v%-8s %s (%s)\n", pl.ID, stateLabel, ver, pl.Manifest.Name, pl.Source)
			if summary := formatAppliedSummary(pl.Applied); summary != "" {
				fmt.Printf("  applied: %s\n", summary)
			}
			for _, w := range pl.Warnings {
				fmt.Printf("  warning: %s\n", w)
			}
		}
		return nil

	case "add", "install":
		fs := flag.NewFlagSet("plugin add", flag.ExitOnError)
		enable := fs.Bool("enable", true, "enable plugin immediately after installing")
		force := fs.Bool("force", false, "reinstall and replace an already installed plugin")
		_ = fs.Parse(reorderFlagsFirst(rest, nil))
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: amb plugin add <source> [--enable=true] [--force]")
		}

		mgr := plugins.NewManager(adapter, secrets)
		pl, warnings, err := mgr.Install(ctx, fs.Arg(0), plugins.InstallOptions{
			Enable: *enable,
			Force:  *force,
		})
		if err != nil {
			return err
		}
		status := "installed (disabled)"
		if pl.Enabled {
			status = "installed and enabled"
		}
		fmt.Printf("Plugin %q %s -> %s\n", pl.ID, status, pl.InstallDir)
		if summary := formatAppliedSummary(pl.Applied); summary != "" {
			fmt.Printf("  applied: %s\n", summary)
		}
		for _, w := range warnings {
			fmt.Printf("  warning: %s\n", w)
		}
		return nil

	case "enable":
		if len(rest) < 1 {
			return fmt.Errorf("usage: amb plugin enable <id>")
		}
		mgr := plugins.NewManager(adapter, secrets)
		pl, warnings, err := mgr.Enable(rest[0])
		if err != nil {
			return err
		}
		fmt.Printf("Enabled plugin %q\n", pl.ID)
		if summary := formatAppliedSummary(pl.Applied); summary != "" {
			fmt.Printf("  applied: %s\n", summary)
		}
		for _, w := range warnings {
			fmt.Printf("  warning: %s\n", w)
		}
		return nil

	case "disable":
		if len(rest) < 1 {
			return fmt.Errorf("usage: amb plugin disable <id>")
		}
		mgr := plugins.NewManager(adapter, nil)
		pl, err := mgr.Disable(rest[0])
		if err != nil {
			return err
		}
		fmt.Printf("Disabled plugin %q (unwound plugin-managed servers, wrappers, permissions, and skills)\n", pl.ID)
		return nil

	case "remove", "uninstall", "rm":
		if len(rest) < 1 {
			return fmt.Errorf("usage: amb plugin remove <id>")
		}
		mgr := plugins.NewManager(adapter, nil)
		if err := mgr.Remove(rest[0]); err != nil {
			return err
		}
		fmt.Printf("Removed plugin %q\n", rest[0])
		return nil

	case "init":
		fs := flag.NewFlagSet("plugin init", flag.ExitOnError)
		id := fs.String("id", "", "plugin slug id (defaults to directory name)")
		name := fs.String("name", "", "human-readable plugin name")
		_ = fs.Parse(reorderFlagsFirst(rest, map[string]bool{
			"--id": true, "-id": true,
			"--name": true, "-name": true,
		}))
		dir := "."
		if fs.NArg() > 0 {
			dir = fs.Arg(0)
		}
		mgr := plugins.NewManager(adapter, nil)
		manifestPath, err := mgr.InitScaffold(dir, *id, *name)
		if err != nil {
			return err
		}
		fmt.Printf("Created starter plugin bundle at %s\n", manifestPath)
		fmt.Printf("Install and enable with: amb plugin add %s\n", dir)
		return nil

	case "index":
		return runPluginIndex(ctx, adapter, rest)

	default:
		return fmt.Errorf("unknown plugin subcommand %q (expected list, add, enable, disable, remove, init, or index)", sub)
	}
}

func runPluginIndex(ctx context.Context, adapter platform.Adapter, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: amb plugin index <list|add|remove|refresh> [args]")
	}
	sub := args[0]
	rest := args[1:]
	mgr := plugins.NewManager(adapter, nil)

	switch sub {
	case "list":
		fs := flag.NewFlagSet("plugin index list", flag.ExitOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(rest)

		indexes, err := mgr.ListIndexes()
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(indexes)
		}
		if len(indexes) == 0 {
			fmt.Println("No custom plugin indexes configured. Add one with: amb plugin index add <path|url>")
			return nil
		}
		for _, idx := range indexes {
			fmt.Printf("%-20s %-24s (%d plugins) %s\n", idx.ID, idx.Name, len(idx.Plugins), idx.Source)
			if idx.LastError != "" {
				fmt.Printf("  last_error: %s\n", idx.LastError)
			}
		}
		return nil

	case "add":
		fs := flag.NewFlagSet("plugin index add", flag.ExitOnError)
		id := fs.String("id", "", "custom index id")
		_ = fs.Parse(reorderFlagsFirst(rest, map[string]bool{"--id": true, "-id": true}))
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: amb plugin index add <source> [--id slug]")
		}
		idx, err := mgr.AddIndex(ctx, fs.Arg(0), *id)
		if err != nil {
			return err
		}
		fmt.Printf("Registered plugin index %q (%s) with %d plugins\n", idx.ID, idx.Name, len(idx.Plugins))
		return nil

	case "remove", "rm":
		if len(rest) < 1 {
			return fmt.Errorf("usage: amb plugin index remove <id>")
		}
		if err := mgr.RemoveIndex(rest[0]); err != nil {
			return err
		}
		fmt.Printf("Removed plugin index %q\n", rest[0])
		return nil

	case "refresh":
		targetID := ""
		if len(rest) > 0 {
			targetID = rest[0]
		}
		indexes, err := mgr.RefreshIndexes(ctx, targetID)
		if err != nil {
			return err
		}
		fmt.Printf("Refreshed %d plugin index(es)\n", len(indexes))
		return nil

	default:
		return fmt.Errorf("unknown plugin index subcommand %q (expected list, add, remove, or refresh)", sub)
	}
}

func reorderFlagsFirst(args []string, valueFlags map[string]bool) []string {
	var flagsOut, posOut []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posOut = append(posOut, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			flagsOut = append(flagsOut, arg)
			if !strings.Contains(arg, "=") && valueFlags[arg] && i+1 < len(args) {
				i++
				flagsOut = append(flagsOut, args[i])
			}
			continue
		}
		posOut = append(posOut, arg)
	}
	return append(flagsOut, posOut...)
}

func formatAppliedSummary(a plugins.AppliedEffects) string {
	var parts []string
	if len(a.Servers) > 0 {
		parts = append(parts, fmt.Sprintf("servers=%s", strings.Join(a.Servers, ",")))
	}
	if len(a.Commands) > 0 {
		parts = append(parts, fmt.Sprintf("commands=%s", strings.Join(a.Commands, ",")))
	}
	if len(a.OpenAPI) > 0 {
		parts = append(parts, fmt.Sprintf("openapi=%s", strings.Join(a.OpenAPI, ",")))
	}
	if len(a.Skills) > 0 {
		parts = append(parts, fmt.Sprintf("skills=%s", strings.Join(a.Skills, ",")))
	}
	permTotal := len(a.PermAllow) + len(a.PermDeny) + len(a.PermApproval)
	if permTotal > 0 {
		parts = append(parts, fmt.Sprintf("permissions=%d", permTotal))
	}
	if len(a.Fallbacks) > 0 {
		parts = append(parts, fmt.Sprintf("fallbacks=%d", len(a.Fallbacks)))
	}
	return strings.Join(parts, " ")
}

func runExport(adapter platform.Adapter, args []string) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	outPath := fs.String("out", "amb-export.yaml", "output file path")
	includeMem := fs.Bool("include-memory", false, "include shared memory notes in export")
	_ = fs.Parse(args)

	cfgDir, err := adapter.ConfigDir()
	if err != nil {
		return err
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return err
	}
	var notes []registry.ExportedNote
	if *includeMem {
		memPath, _ := adapter.MemoryPath()
		list, err := memory.New(memPath).List()
		if err != nil {
			return err
		}
		for _, n := range list {
			notes = append(notes, registry.ExportedNote{
				ID:        n.ID,
				Title:     n.Title,
				Body:      n.Body,
				Tags:      n.Tags,
				UpdatedAt: n.UpdatedAt,
			})
		}
	}
	bundle := registry.BuildExport(cfg, notes)
	if err := registry.WriteExport(*outPath, bundle); err != nil {
		return err
	}
	fmt.Printf("Exported portable setup to %s (secrets and machine tokens excluded)\n", *outPath)
	return nil
}

func runImport(adapter platform.Adapter, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: amb import <file.yaml>")
	}
	bundle, err := registry.ReadExport(args[0])
	if err != nil {
		return err
	}
	cfgDir, err := adapter.ConfigDir()
	if err != nil {
		return err
	}
	localCfg, err := registry.Load(cfgDir)
	if err != nil {
		return err
	}
	merged := registry.ApplyExport(localCfg, bundle)
	if err := registry.Save(cfgDir, merged); err != nil {
		return err
	}
	if len(bundle.MemoryNotes) > 0 {
		memPath, _ := adapter.MemoryPath()
		notes := make([]memory.Note, 0, len(bundle.MemoryNotes))
		for _, en := range bundle.MemoryNotes {
			notes = append(notes, memory.Note{
				ID:        en.ID,
				Title:     en.Title,
				Body:      en.Body,
				Tags:      en.Tags,
				UpdatedAt: en.UpdatedAt,
			})
		}
		if err := memory.New(memPath).ReplaceAll(notes); err != nil {
			return err
		}
	}
	fmt.Printf("Imported portable setup into %s (run 'amb doctor' to verify local wrapper availability)\n", registry.ConfigPath(cfgDir))
	return nil
}

func runApprove(adapter platform.Adapter, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: amb approve <list|grant|deny> [id]")
	}
	appPath, err := adapter.ApprovalsPath()
	if err != nil {
		return err
	}
	store := permissions.NewApprovalStore(appPath)

	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("approve list", flag.ExitOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(args[1:])
		list, err := store.List()
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(list)
		}
		if len(list) == 0 {
			fmt.Println("No approval requests recorded.")
			return nil
		}
		for _, r := range list {
			fmt.Printf("%-12s [%-8s] %-26s expires=%s\n", r.ID, r.Status, r.Tool, r.ExpiresAt.Format(time.RFC3339))
			if r.Reason != "" {
				fmt.Printf("  reason: %s\n", r.Reason)
			}
		}
		return nil

	case "grant", "allow":
		if len(args) < 2 {
			return fmt.Errorf("usage: amb approve grant <id>")
		}
		req, err := store.Grant(args[1])
		if err != nil {
			return err
		}
		fmt.Printf("Approved %s for tool %q (single-use; expires %s)\n", req.ID, req.Tool, req.ExpiresAt.Format(time.RFC3339))
		return nil

	case "deny":
		if len(args) < 2 {
			return fmt.Errorf("usage: amb approve deny <id>")
		}
		req, err := store.Deny(args[1])
		if err != nil {
			return err
		}
		fmt.Printf("Denied %s for tool %q\n", req.ID, req.Tool)
		return nil

	default:
		return fmt.Errorf("unknown approve subcommand %q (expected list, grant, or deny)", args[0])
	}
}

func runProject(adapter platform.Adapter, secrets platform.SecretStore, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: amb project <list|create|capture|use|delete> [args]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("project list", flag.ExitOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(rest)

		resp, err := projects.NewManager(adapter, nil).List()
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(resp)
		}
		if len(resp.Projects) == 0 {
			fmt.Println("No projects saved yet. Run 'amb project capture <id>' or 'amb project create <id>'.")
			return nil
		}
		for _, proj := range resp.Projects {
			marker := " "
			if proj.ID == resp.ActiveProjectID {
				marker = "*"
			}
			fmt.Printf("%s %-20s %-24s servers=%d plugins=%d skills=%d\n",
				marker, proj.ID, proj.Name, len(proj.Servers), len(proj.Plugins), len(proj.Skills))
			if proj.Path != "" {
				fmt.Printf("    path: %s\n", proj.Path)
			}
		}
		return nil

	case "create", "save":
		fs := flag.NewFlagSet("project create", flag.ExitOnError)
		name := fs.String("name", "", "project display name")
		projPath := fs.String("path", "", "project folder path")
		desc := fs.String("desc", "", "project description")
		serversCSV := fs.String("servers", "", "comma-separated MCP server names")
		pluginsCSV := fs.String("plugins", "", "comma-separated plugin bundle IDs")
		skillsCSV := fs.String("skills", "", "comma-separated hub skill slugs")
		rulesText := fs.String("rules", "", "project-specific agent preferences/rules")
		targetsCSV := fs.String("targets", "", "comma-separated sync targets (claude,codex,gemini,opencode,hermes)")
		_ = fs.Parse(reorderFlagsFirst(rest, map[string]bool{
			"--name": true, "-name": true,
			"--path": true, "-path": true,
			"--desc": true, "-desc": true,
			"--servers": true, "-servers": true,
			"--plugins": true, "-plugins": true,
			"--skills": true, "-skills": true,
			"--rules": true, "-rules": true,
			"--targets": true, "-targets": true,
		}))
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: amb project create <id> [--name ...] [--path ...] [--servers a,b] [--plugins p1] [--skills s1]")
		}
		saved, err := projects.NewManager(adapter, nil).Save(projects.Project{
			ID:           fs.Arg(0),
			Name:         *name,
			Path:         *projPath,
			Description:  *desc,
			Servers:      splitCSV(*serversCSV),
			Plugins:      splitCSV(*pluginsCSV),
			Skills:       splitCSV(*skillsCSV),
			Rules:        *rulesText,
			RulesTargets: splitCSV(*targetsCSV),
		})
		if err != nil {
			return err
		}
		fmt.Printf("Saved project %q (%s)\n", saved.ID, saved.Name)
		return nil

	case "capture", "snapshot":
		fs := flag.NewFlagSet("project capture", flag.ExitOnError)
		name := fs.String("name", "", "project display name")
		projPath := fs.String("path", "", "project folder path")
		desc := fs.String("desc", "", "project description")
		_ = fs.Parse(reorderFlagsFirst(rest, map[string]bool{
			"--name": true, "-name": true,
			"--path": true, "-path": true,
			"--desc": true, "-desc": true,
		}))
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: amb project capture <id> [--name ...] [--path ...] [--desc ...]")
		}
		saved, err := projects.NewManager(adapter, nil).Capture(fs.Arg(0), *name, *desc, *projPath)
		if err != nil {
			return err
		}
		fmt.Printf("Captured project %q (%s): servers=%d plugins=%d skills=%d\n",
			saved.ID, saved.Name, len(saved.Servers), len(saved.Plugins), len(saved.Skills))
		return nil

	case "use", "switch", "activate":
		fs := flag.NewFlagSet("project use", flag.ExitOnError)
		syncRules := fs.Bool("sync-rules", true, "sync project rules across connected agents")
		syncSkills := fs.Bool("sync-skills", true, "copy-sync project skills across connected agents")
		_ = fs.Parse(reorderFlagsFirst(rest, nil))
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: amb project use <id> [--sync-rules=true] [--sync-skills=true]")
		}
		res, err := projects.NewManager(adapter, secrets).Activate(fs.Arg(0), projects.ActivateOptions{
			SyncRules:  *syncRules,
			SyncSkills: *syncSkills,
		})
		if err != nil {
			return err
		}
		fmt.Printf("Switched to project %q (%s)\n", res.Project.ID, res.Project.Name)
		if len(res.EnabledPlugins) > 0 {
			fmt.Printf("  enabled plugins: %s\n", strings.Join(res.EnabledPlugins, ", "))
		}
		if len(res.DisabledPlugins) > 0 {
			fmt.Printf("  disabled plugins: %s\n", strings.Join(res.DisabledPlugins, ", "))
		}
		if len(res.EnabledServers) > 0 {
			fmt.Printf("  enabled servers: %s\n", strings.Join(res.EnabledServers, ", "))
		}
		if len(res.DisabledServers) > 0 {
			fmt.Printf("  disabled servers: %s\n", strings.Join(res.DisabledServers, ", "))
		}
		if len(res.SyncedRules) > 0 {
			fmt.Printf("  synced rules targets: %d\n", len(res.SyncedRules))
		}
		if len(res.SyncedSkills) > 0 {
			fmt.Printf("  synced skill entries: %d\n", len(res.SyncedSkills))
		}
		for _, w := range res.Warnings {
			fmt.Printf("  warning: %s\n", w)
		}
		return nil

	case "delete", "remove", "rm":
		if len(rest) < 1 {
			return fmt.Errorf("usage: amb project delete <id>")
		}
		if err := projects.NewManager(adapter, nil).Delete(rest[0]); err != nil {
			return err
		}
		fmt.Printf("Deleted project %q\n", rest[0])
		return nil

	default:
		return fmt.Errorf("unknown project subcommand %q (expected list, create, capture, use, or delete)", sub)
	}
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func printJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
