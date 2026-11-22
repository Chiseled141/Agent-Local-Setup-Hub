package doctor

import (
	"fmt"
	"os"
	"strings"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/installer"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/wrapper"
)

// Check represents one diagnostic result.
type Check struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // "ok", "warn", "fail"
	Message string `json:"message"`
}

// Report aggregates all amb doctor checks.
type Report struct {
	OS     string  `json:"os"`
	Checks []Check `json:"checks"`
}

// Run executes all local health checks.
func Run(p platform.Adapter) *Report {
	rep := &Report{OS: p.OS()}

	// 1. Config check.
	cfgDir, err := p.ConfigDir()
	if err != nil {
		rep.Checks = append(rep.Checks, Check{Name: "config", Status: "fail", Message: err.Error()})
		return rep
	}
	cfgPath := registry.ConfigPath(cfgDir)
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		rep.Checks = append(rep.Checks, Check{Name: "config", Status: "fail", Message: err.Error()})
		cfg = registry.Default()
	} else if _, statErr := os.Stat(cfgPath); os.IsNotExist(statErr) {
		rep.Checks = append(rep.Checks, Check{Name: "config", Status: "warn", Message: fmt.Sprintf("using defaults (no config file yet at %s)", cfgPath)})
	} else {
		rep.Checks = append(rep.Checks, Check{Name: "config", Status: "ok", Message: fmt.Sprintf("loaded %s", cfgPath)})
	}

	// 2. Agent detection & registration status.
	for _, ag := range installer.AllAdapters() {
		detected, loc := ag.Detect(p)
		agCfgPath, _ := ag.ConfigPath(p)
		registered := false
		if data, err := os.ReadFile(agCfgPath); err == nil {
			if strings.Contains(string(data), "amb") {
				registered = true
			}
		}
		switch {
		case detected && registered:
			rep.Checks = append(rep.Checks, Check{
				Name:    "agent:" + ag.Name(),
				Status:  "ok",
				Message: fmt.Sprintf("detected (%s) and amb registered in %s", loc, agCfgPath),
			})
		case detected && !registered:
			rep.Checks = append(rep.Checks, Check{
				Name:    "agent:" + ag.Name(),
				Status:  "warn",
				Message: fmt.Sprintf("detected (%s) but amb not registered yet (run: amb install)", loc),
			})
		default:
			rep.Checks = append(rep.Checks, Check{
				Name:    "agent:" + ag.Name(),
				Status:  "ok",
				Message: "not installed on this machine",
			})
		}
	}

	// 3. Command wrapper availability.
	for _, wt := range wrapper.BuildCommandTools(p, cfg.Wrappers.Commands) {
		if wt.Available {
			rep.Checks = append(rep.Checks, Check{Name: "wrapper:" + wt.Name, Status: "ok", Message: "available"})
		} else {
			rep.Checks = append(rep.Checks, Check{Name: "wrapper:" + wt.Name, Status: "warn", Message: wt.Unavailable})
		}
	}

	// 4. OpenAPI wrapper availability.
	for _, oa := range cfg.Wrappers.OpenAPI {
		if _, err := os.Stat(oa.SpecPath); err != nil {
			rep.Checks = append(rep.Checks, Check{
				Name:    "wrapper:openapi:" + oa.Name,
				Status:  "warn",
				Message: fmt.Sprintf("unavailable here: spec %s not readable", oa.SpecPath),
			})
		} else {
			rep.Checks = append(rep.Checks, Check{
				Name:    "wrapper:openapi:" + oa.Name,
				Status:  "ok",
				Message: fmt.Sprintf("spec readable (%s)", oa.SpecPath),
			})
		}
	}

	// 5. Audit log check.
	if auditPath, err := p.AuditLogPath(); err == nil {
		al := audit.New(auditPath)
		entries, err := al.Tail(5)
		if err != nil {
			rep.Checks = append(rep.Checks, Check{Name: "audit_log", Status: "warn", Message: err.Error()})
		} else {
			rep.Checks = append(rep.Checks, Check{
				Name:    "audit_log",
				Status:  "ok",
				Message: fmt.Sprintf("%s (%d recent entries)", auditPath, len(entries)),
			})
		}
	}

	return rep
}
