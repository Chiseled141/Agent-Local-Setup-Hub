package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

type Target struct {
	Socket   string `json:"socket"`
	ThreadID string `json:"thread_id"`
	Name     string `json:"name"`
	Cwd      string `json:"cwd"`
}

func Selected(configDir string) (*Target, error) {
	data, err := os.ReadFile(filepath.Join(configDir, "student.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var t Target
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func Disconnect(configDir string) error {
	err := os.Remove(filepath.Join(configDir, "student.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ListStudents queries loaded threads only; archived conversations never become candidates.
func ListStudents(ctx context.Context, socket string) ([]Target, error) {
	if !filepath.IsAbs(socket) {
		return nil, errors.New("enter an absolute Codex socket path")
	}
	c, closeConn, err := connect(ctx, socket)
	if err != nil {
		return nil, err
	}
	defer closeConn()
	result := []Target{}
	cursor := ""
	for {
		var page struct {
			Data       []string
			NextCursor string
		}
		params := map[string]any{"limit": 100}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if err := c.call("thread/loaded/list", params, &page); err != nil {
			return nil, err
		}
		for _, id := range page.Data {
			var info struct {
				Thread struct {
					ID, Name, Cwd string
					Status        struct{ Type string }
				}
			}
			if err := c.call("thread/read", map[string]any{"threadId": id}, &info); err != nil {
				continue
			}
			t := info.Thread
			if t.ID != id || (t.Status.Type != "active" && t.Status.Type != "idle") {
				continue
			}
			result = append(result, Target{Socket: socket, ThreadID: id, Name: t.Name, Cwd: t.Cwd})
		}
		if page.NextCursor == "" {
			return result, nil
		}
		if page.NextCursor == cursor {
			return nil, errors.New("repeated session cursor from Codex")
		}
		cursor = page.NextCursor
	}
}

func Select(ctx context.Context, configDir, socket, id string) (*Target, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, errors.New("select a valid Codex session")
	}
	list, err := ListStudents(ctx, socket)
	if err != nil {
		return nil, err
	}
	for _, t := range list {
		if t.ThreadID != id {
			continue
		}
		if err := os.MkdirAll(configDir, 0700); err != nil {
			return nil, err
		}
		f, err := os.CreateTemp(configDir, ".student-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		if err = json.NewEncoder(f).Encode(t); err != nil {
			f.Close()
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
		if err = os.Rename(f.Name(), filepath.Join(configDir, "student.json")); err != nil {
			return nil, err
		}
		return &t, nil
	}
	return nil, fmt.Errorf("session %s is no longer running on that socket", id)
}
