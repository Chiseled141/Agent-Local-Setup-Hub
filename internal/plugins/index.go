package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const indexesFileName = "indexes.json"

var nonSlugChars = regexp.MustCompile(`[^a-z0-9_-]+`)

// PluginIndexEntry describes an installable plugin advertised by a custom plugin index.
type PluginIndexEntry struct {
	ID          string   `yaml:"id" json:"id"`
	Name        string   `yaml:"name,omitempty" json:"name,omitempty"`
	Version     string   `yaml:"version,omitempty" json:"version,omitempty"`
	Category    string   `yaml:"category,omitempty" json:"category,omitempty"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"`
	Author      string   `yaml:"author,omitempty" json:"author,omitempty"`
	Icon        string   `yaml:"icon,omitempty" json:"icon,omitempty"`
	Tags        []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Source      string   `yaml:"source" json:"source"`
	Homepage    string   `yaml:"homepage,omitempty" json:"homepage,omitempty"`
}

// PluginIndexDocument is the YAML/JSON format of a custom plugin index file or URL.
type PluginIndexDocument struct {
	Version     int                `yaml:"version" json:"version"`
	Name        string             `yaml:"name" json:"name"`
	Description string             `yaml:"description,omitempty" json:"description,omitempty"`
	Plugins     []PluginIndexEntry `yaml:"plugins" json:"plugins"`
}

// RegisteredIndex stores a configured plugin index and its cached entries.
type RegisteredIndex struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	Source      string             `json:"source"`
	UpdatedAt   time.Time          `json:"updated_at"`
	Plugins     []PluginIndexEntry `json:"plugins"`
	LastError   string             `json:"last_error,omitempty"`
}

// IndexStore persists registered custom plugin indexes in <PluginsDir>/indexes.json.
type IndexStore struct {
	Version int               `json:"version"`
	Indexes []RegisteredIndex `json:"indexes"`
}

func (m *Manager) indexesPath() (string, error) {
	dir, err := m.adapter.PluginsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, indexesFileName), nil
}

func (m *Manager) loadIndexStore() (*IndexStore, error) {
	p, err := m.indexesPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &IndexStore{Version: 1, Indexes: []RegisteredIndex{}}, nil
		}
		return nil, fmt.Errorf("read plugin indexes %s: %w", p, err)
	}
	var st IndexStore
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse plugin indexes %s: %w", p, err)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Indexes == nil {
		st.Indexes = []RegisteredIndex{}
	}
	return &st, nil
}

func (m *Manager) saveIndexStore(st *IndexStore) error {
	if st == nil {
		return fmt.Errorf("index store is nil")
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Indexes == nil {
		st.Indexes = []RegisteredIndex{}
	}
	p, err := m.indexesPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal plugin indexes: %w", err)
	}
	return writeFileAtomic(p, append(data, '\n'), 0o600)
}

// ListIndexes returns all configured custom plugin indexes and their cached entries.
func (m *Manager) ListIndexes() ([]RegisteredIndex, error) {
	st, err := m.loadIndexStore()
	if err != nil {
		return nil, err
	}
	out := make([]RegisteredIndex, len(st.Indexes))
	copy(out, st.Indexes)
	return out, nil
}

// AddIndex fetches, parses, and registers a local or remote custom plugin index.
func (m *Manager) AddIndex(ctx context.Context, source, customID string) (*RegisteredIndex, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, fmt.Errorf("index source path or URL cannot be empty")
	}
	customID = strings.TrimSpace(customID)
	if customID != "" {
		if err := ValidateID(customID); err != nil {
			return nil, fmt.Errorf("invalid index id: %w", err)
		}
	}

	canonicalSource := source
	if !isRemoteURL(source) {
		abs, err := filepath.Abs(source)
		if err != nil {
			return nil, fmt.Errorf("resolve index path %q: %w", source, err)
		}
		canonicalSource = abs
	}

	idx, err := m.fetchAndParseIndex(ctx, canonicalSource, customID)
	if err != nil {
		return nil, err
	}

	st, err := m.loadIndexStore()
	if err != nil {
		return nil, err
	}

	replaced := false
	for i := range st.Indexes {
		if st.Indexes[i].ID == idx.ID {
			st.Indexes[i] = *idx
			replaced = true
			break
		}
	}
	if !replaced {
		st.Indexes = append(st.Indexes, *idx)
	}
	if err := m.saveIndexStore(st); err != nil {
		return nil, err
	}
	return idx, nil
}

// RemoveIndex deletes a registered custom plugin index by ID.
func (m *Manager) RemoveIndex(id string) error {
	id = strings.TrimSpace(id)
	if err := ValidateID(id); err != nil {
		return fmt.Errorf("invalid index id: %w", err)
	}
	st, err := m.loadIndexStore()
	if err != nil {
		return err
	}
	filtered := make([]RegisteredIndex, 0, len(st.Indexes))
	found := false
	for _, idx := range st.Indexes {
		if idx.ID == id {
			found = true
			continue
		}
		filtered = append(filtered, idx)
	}
	if !found {
		return fmt.Errorf("plugin index %q not found", id)
	}
	st.Indexes = filtered
	return m.saveIndexStore(st)
}

// RefreshIndexes re-fetches either the specified index ID or all configured indexes.
func (m *Manager) RefreshIndexes(ctx context.Context, id string) ([]RegisteredIndex, error) {
	id = strings.TrimSpace(id)
	if id != "" {
		if err := ValidateID(id); err != nil {
			return nil, fmt.Errorf("invalid index id: %w", err)
		}
	}

	st, err := m.loadIndexStore()
	if err != nil {
		return nil, err
	}

	if id != "" {
		matched := false
		var targetErr error
		for i := range st.Indexes {
			if st.Indexes[i].ID != id {
				continue
			}
			matched = true
			updated, fetchErr := m.fetchAndParseIndex(ctx, st.Indexes[i].Source, st.Indexes[i].ID)
			if fetchErr != nil {
				st.Indexes[i].LastError = fetchErr.Error()
				targetErr = fetchErr
			} else {
				st.Indexes[i] = *updated
			}
			break
		}
		if !matched {
			return nil, fmt.Errorf("plugin index %q not found", id)
		}
		if saveErr := m.saveIndexStore(st); saveErr != nil {
			return nil, saveErr
		}
		if targetErr != nil {
			return nil, targetErr
		}
		return st.Indexes, nil
	}

	for i := range st.Indexes {
		updated, fetchErr := m.fetchAndParseIndex(ctx, st.Indexes[i].Source, st.Indexes[i].ID)
		if fetchErr != nil {
			st.Indexes[i].LastError = fetchErr.Error()
			continue
		}
		st.Indexes[i] = *updated
	}
	if err := m.saveIndexStore(st); err != nil {
		return nil, err
	}
	return st.Indexes, nil
}

// FindInIndexes searches cached custom plugin indexes for an entry matching pluginID.
func (m *Manager) FindInIndexes(pluginID string) (*PluginIndexEntry, string, error) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return nil, "", nil
	}
	st, err := m.loadIndexStore()
	if err != nil {
		return nil, "", err
	}
	for _, idx := range st.Indexes {
		for i := range idx.Plugins {
			if idx.Plugins[i].ID == pluginID {
				cp := idx.Plugins[i]
				return &cp, idx.ID, nil
			}
		}
	}
	return nil, "", nil
}

func (m *Manager) fetchAndParseIndex(ctx context.Context, source, fixedID string) (*RegisteredIndex, error) {
	data, baseDir, baseURL, err := FetchRawBytes(ctx, source, maxManifestBytes, m.fetchOpts)
	if err != nil {
		return nil, err
	}
	var doc PluginIndexDocument
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse plugin index %s: %w", source, err)
	}
	if doc.Version > 1 {
		return nil, fmt.Errorf("unsupported plugin index version %d", doc.Version)
	}

	id := fixedID
	if id == "" {
		candidate := strings.TrimSpace(doc.Name)
		if candidate == "" {
			if isRemoteURL(source) {
				if u, uErr := url.Parse(source); uErr == nil {
					candidate = u.Hostname() + "-" + strings.TrimSuffix(filepath.Base(u.Path), filepath.Ext(u.Path))
				}
			} else {
				candidate = strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
			}
		}
		id = slugifyID(candidate)
	}
	if err := ValidateID(id); err != nil {
		return nil, fmt.Errorf("derived index id %q: %w", id, err)
	}

	name := strings.TrimSpace(doc.Name)
	if name == "" {
		name = id
	}

	seenEntries := make(map[string]bool, len(doc.Plugins))
	entries := make([]PluginIndexEntry, 0, len(doc.Plugins))
	for i, entry := range doc.Plugins {
		entry.ID = strings.TrimSpace(entry.ID)
		if err := ValidateID(entry.ID); err != nil {
			return nil, fmt.Errorf("index %q plugins[%d]: %w", id, i, err)
		}
		if seenEntries[entry.ID] {
			return nil, fmt.Errorf("index %q has duplicate plugin id %q", id, entry.ID)
		}
		seenEntries[entry.ID] = true

		entry.Source = strings.TrimSpace(entry.Source)
		if entry.Source == "" {
			return nil, fmt.Errorf("index %q plugin %q missing source", id, entry.ID)
		}
		resolvedSrc, err := resolveIndexEntrySource(entry.Source, baseDir, baseURL)
		if err != nil {
			return nil, fmt.Errorf("index %q plugin %q source: %w", id, entry.ID, err)
		}
		entry.Source = resolvedSrc

		entry.Name = strings.TrimSpace(entry.Name)
		if entry.Name == "" {
			entry.Name = entry.ID
		}
		entry.Category = strings.TrimSpace(entry.Category)
		if entry.Category == "" {
			entry.Category = "Community"
		}
		entry.Icon = SanitizeIconPath(entry.Icon)
		entries = append(entries, entry)
	}

	return &RegisteredIndex{
		ID:          id,
		Name:        name,
		Description: strings.TrimSpace(doc.Description),
		Source:      source,
		UpdatedAt:   time.Now().UTC(),
		Plugins:     entries,
	}, nil
}

func resolveIndexEntrySource(entrySource, baseDir, baseURL string) (string, error) {
	if _, ok := ParseGitHubSource(entrySource); ok || isRemoteURL(entrySource) {
		return entrySource, nil
	}
	if filepath.IsAbs(entrySource) {
		return entrySource, nil
	}
	if baseURL != "" {
		base, err := url.Parse(baseURL)
		if err != nil {
			return "", err
		}
		ref, err := url.Parse(entrySource)
		if err != nil {
			return "", err
		}
		return base.ResolveReference(ref).String(), nil
	}
	if baseDir != "" {
		if strings.ContainsRune(entrySource, '\\') {
			return "", fmt.Errorf("backslashes are not permitted in relative index source %q", entrySource)
		}
		return filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(entrySource))), nil
	}
	return entrySource, nil
}

func slugifyID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = nonSlugChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	if len(s) > 64 {
		s = strings.Trim(s[:64], "-_")
	}
	if s == "" || ValidateID(s) != nil {
		return "custom-index"
	}
	return s
}
