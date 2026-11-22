package registry

import (
	"path/filepath"
	"testing"
)

func TestLoadSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load default failed: %v", err)
	}
	cfg.Servers = append(cfg.Servers, ServerConfig{
		Name:    "docs",
		Enabled: true,
		Command: "npx",
		Args:    []string{"-y", "@example/docs"},
	})
	if err := Save(dir, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	reloaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load saved failed: %v", err)
	}
	if len(reloaded.Servers) != 1 || reloaded.Servers[0].Name != "docs" {
		t.Fatalf("unexpected servers: %+v", reloaded.Servers)
	}
}

func TestExportExcludesHTTPTokenAndPreservesLocalOnImport(t *testing.T) {
	src := Default()
	src.HTTP.Token = "secret-local-token"
	src.Rules.Preferences = "- Always run tests."

	bundle := BuildExport(src, nil)
	exportPath := filepath.Join(t.TempDir(), "amb-export.yaml")
	if err := WriteExport(exportPath, bundle); err != nil {
		t.Fatalf("WriteExport failed: %v", err)
	}

	readBack, err := ReadExport(exportPath)
	if err != nil {
		t.Fatalf("ReadExport failed: %v", err)
	}

	dstLocal := Default()
	dstLocal.HTTP.Token = "dst-machine-token"
	merged := ApplyExport(dstLocal, readBack)

	if merged.HTTP.Token != "dst-machine-token" {
		t.Fatalf("expected destination HTTP token preserved, got %q", merged.HTTP.Token)
	}
	if merged.Rules.Preferences != "- Always run tests." {
		t.Fatalf("expected imported rules, got %q", merged.Rules.Preferences)
	}
}
