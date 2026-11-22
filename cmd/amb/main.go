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
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/pool"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/rules"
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
	fmt.Print(`amb — Local setup hub for Claude Code, Codex CLI, and Gemini CLI

Usage:
  amb serve [--http] [--host 127.0.0.1] [--port 4317]   Run the MCP server (stdio by default, or localhost HTTP)
  amb ui [--host 127.0.0.1] [--port 4317]               Launch the localhost settings web UI
  amb init                                              Create a starter config.yaml in your OS config folder
  amb install [--dry-run] [--all] [--agents ...]        Register amb in Claude Code, Codex CLI, and Gemini CLI
  amb uninstall [--dry-run] [--agents ...]              Remove amb from agent configs without overwriting others
  amb doctor [--json]                                   Check config, detected agents, wrappers, and audit log
  amb rules <sync|remove> [--dry-run]                   Sync shared preferences into agent rules files (no symlinks)
  amb env [--json]                                      Scan and display this machine's environment map
  amb secret <set|check|delete> <KEY> [VALUE]           Manage secrets in your OS keychain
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if !*useHTTP {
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
	agentsCSV := fs.String("agents", "", "comma-separated list of agents (claude,codex,gemini)")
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
	agentsCSV := fs.String("agents", "", "comma-separated list of agents (claude,codex,gemini)")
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
