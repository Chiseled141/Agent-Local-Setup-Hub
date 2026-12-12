package projects

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
	"gopkg.in/yaml.v3"
)

// Lesson describes one immutable version of the skill and its reference task.
type Lesson struct {
	Skill         string `json:"skill" jsonschema:"short lowercase skill slug"`
	Prompt        string `json:"prompt" jsonschema:"original task prompt"`
	StartingPoint string `json:"starting_point" jsonschema:"starting revision or instructions for preparing the original inputs"`
	Student       string `json:"student" jsonschema:"intended student model and agent harness"`
	Instructions  string `json:"instructions" jsonschema:"reusable Markdown instructions for the student"`
	Reference     string `json:"reference" jsonschema:"mentor's observed reference result and checks for comparing a trial"`
}

type Trial struct {
	ID      string `json:"id" jsonschema:"distinct lowercase slug for this attempt; reuse when retrying its submission"`
	Student string `json:"student" jsonschema:"actual model and harness used"`
	Result  string `json:"result" jsonschema:"observed output, check results, and differences from the reference"`
	Passed  bool   `json:"passed" jsonschema:"whether the mentor verified the trial against the reference"`
}

type TrainingRequest struct {
	Action    string  `json:"action" jsonschema:"list, draft, practice, trial, review, or publish"`
	ProjectID string  `json:"project_id" jsonschema:"active project ID"`
	Version   string  `json:"version,omitempty" jsonschema:"version returned by draft, required after drafting"`
	Lesson    *Lesson `json:"lesson,omitempty" jsonschema:"complete lesson for draft"`
	Trial     *Trial  `json:"trial,omitempty" jsonschema:"mentor evaluation of a completed student attempt, for trial"`
}

// saveRecord makes completed records visible atomically. Replays with identical
// contents succeed, while a conflicting writer cannot replace a nonempty directory.
func saveRecord(dir, file string, data []byte) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".training-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := os.WriteFile(filepath.Join(stage, file), data, 0600); err != nil {
		return err
	}
	if err := os.Rename(stage, dir); err != nil {
		prior, readErr := os.ReadFile(filepath.Join(dir, file))
		if readErr == nil && bytes.Equal(prior, data) {
			return nil
		}
		return fmt.Errorf("could not save %s: %w", filepath.Base(dir), err)
	}
	return nil
}

func (m *Manager) Train(req TrainingRequest) (any, error) {
	project, err := m.Active()
	if err != nil {
		return nil, err
	}
	if project == nil || req.ProjectID != project.ID {
		return nil, errors.New("select the matching project in amb first")
	}
	dir, err := m.adapter.ConfigDir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "training", fmt.Sprintf("%s-%d", project.ID, project.CreatedAt.UnixNano()))
	if req.Action == "list" {
		entries, err := os.ReadDir(root)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		versions := []map[string]string{}
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			l, err := readLesson(filepath.Join(root, entry.Name()))
			if err != nil {
				return nil, err
			}
			versions = append(versions, map[string]string{"version": entry.Name(), "skill": l.Skill, "student": l.Student})
		}
		return versions, nil
	}
	if req.Action == "draft" {
		l := req.Lesson
		if l == nil || skills.ValidateSlug(l.Skill) != nil || strings.TrimSpace(l.Prompt) == "" || strings.TrimSpace(l.Reference) == "" || strings.TrimSpace(l.Student) == "" || strings.TrimSpace(l.StartingPoint) == "" || strings.TrimSpace(l.Instructions) == "" {
			return nil, errors.New("provide a skill slug, prompt, starting point, student, instructions, and reference")
		}
		data, err := json.Marshal(l)
		if err != nil {
			return nil, err
		}
		if len(data) > 128*1024 {
			return nil, errors.New("lesson exceeds 128 KiB")
		}
		hash := sha256.Sum256(data)
		version := hex.EncodeToString(hash[:12])
		if err := saveRecord(filepath.Join(root, version), "lesson.json", data); err != nil {
			return nil, err
		}
		return map[string]string{"version": version, "skill": l.Skill}, nil
	}
	decoded, err := hex.DecodeString(req.Version)
	if err != nil || len(decoded) != 12 {
		return nil, errors.New("provide the version returned by draft")
	}
	versionDir := filepath.Join(root, req.Version)
	lesson, err := readLesson(versionDir)
	if err != nil {
		return nil, err
	}
	trialsDir := filepath.Join(versionDir, "trials")
	switch req.Action {
	case "practice":
		return map[string]string{"prompt": lesson.Prompt, "starting_point": lesson.StartingPoint, "student": lesson.Student, "instructions": lesson.Instructions}, nil
	case "trial":
		t := req.Trial
		if t == nil || skills.ValidateSlug(t.ID) != nil || strings.TrimSpace(t.Result) == "" || len(t.Result) > 64*1024 || t.Student != lesson.Student {
			return nil, errors.New("provide a trial ID, the lesson's student, and observed evidence (up to 64 KiB)")
		}
		data, err := json.Marshal(t)
		if err != nil {
			return nil, err
		}
		if err := saveRecord(filepath.Join(trialsDir, t.ID), "trial.json", data); err != nil {
			return nil, err
		}
		return t, nil
	case "review", "publish":
		entries, err := os.ReadDir(trialsDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		trials := []Trial{}
		passed := 0
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(trialsDir, entry.Name(), "trial.json"))
			if err != nil {
				return nil, err
			}
			var trial Trial
			if err := json.Unmarshal(data, &trial); err != nil {
				return nil, err
			}
			trials = append(trials, trial)
			if trial.Passed {
				passed++
			}
		}
		if req.Action == "review" {
			return map[string]any{"lesson": lesson, "version": req.Version, "trials": trials}, nil
		}
		if passed == 0 {
			return nil, errors.New("record a passing trial on this version before publishing")
		}
		hub, err := m.adapter.SkillsDir()
		if err != nil {
			return nil, err
		}
		// A revision-specific slug lets previous accepted versions coexist.
		slug := lesson.Skill[:min(len(lesson.Skill), 39)] + "-" + req.Version
		header, err := yaml.Marshal(map[string]string{"name": slug, "description": lesson.Prompt})
		if err != nil {
			return nil, err
		}
		content := "---\n" + string(header) + "---\n\n" + strings.TrimSpace(lesson.Instructions) + "\n"
		if err := saveRecord(filepath.Join(hub, slug), "SKILL.md", []byte(content)); err != nil {
			return nil, err
		}
		return map[string]string{"skill": slug, "path": filepath.Join(hub, slug, "SKILL.md")}, nil
	default:
		return nil, errors.New("unknown skill training action")
	}
}

func readLesson(dir string) (Lesson, error) {
	var lesson Lesson
	data, err := os.ReadFile(filepath.Join(dir, "lesson.json"))
	if err != nil {
		return lesson, err
	}
	err = json.Unmarshal(data, &lesson)
	return lesson, err
}
