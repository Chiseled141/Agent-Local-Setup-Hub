package projects

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Handoff is the mentor's Markdown brief for the active project.
type Handoff struct {
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Brief     string `json:"brief"`
}

func (m *Manager) handoffPath(project *Project) (string, error) {
	dir, err := m.adapter.ConfigDir()
	if err != nil {
		return "", err
	}
	// Include the creation time so a recreated project starts with a fresh brief.
	return filepath.Join(dir, "handoffs", fmt.Sprintf("%s-%d.md", project.ID, project.CreatedAt.UnixNano())), nil
}

// Distill reads a handoff, or publishes a replacement when brief is supplied.
// Writes require the project ID that the mentor saw before composing the brief.
func (m *Manager) Distill(projectID string, brief *string) (*Handoff, error) {
	project, err := m.Active()
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, errors.New("choose a project in amb first")
	}
	if (brief != nil || projectID != "") && projectID != project.ID {
		return nil, errors.New("the active project differs from the requested project")
	}
	path, err := m.handoffPath(project)
	if err != nil {
		return nil, err
	}
	result := &Handoff{ProjectID: project.ID, Name: project.Name}
	if brief == nil {
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		result.Brief = string(data)
		return result, nil
	}
	result.Brief = strings.TrimSpace(*brief)
	if result.Brief == "" || len(result.Brief) > 64*1024 {
		return nil, errors.New("provide a non-empty project brief of at most 64 KiB")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".mentor-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(result.Brief); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return nil, err
	}
	return result, nil
}
