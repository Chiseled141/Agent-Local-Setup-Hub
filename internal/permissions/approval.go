package permissions

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	ApprovalPending  = "pending"
	ApprovalApproved = "approved"
	ApprovalDenied   = "denied"
	ApprovalConsumed = "consumed"
	ApprovalExpired  = "expired"

	DefaultApprovalTTL = 10 * time.Minute
	maxStoredApprovals = 100
)

// ApprovalRequest represents a single-use, argument-bound host approval record.
type ApprovalRequest struct {
	ID        string         `json:"id"`
	Tool      string         `json:"tool"`
	Source    string         `json:"source,omitempty"`
	Args      map[string]any `json:"args,omitempty"`
	ArgsHash  string         `json:"args_hash"`
	Reason    string         `json:"reason,omitempty"`
	Status    string         `json:"status"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	ExpiresAt time.Time      `json:"expires_at"`
}

// CanonicalArgsHash computes a deterministic SHA-256 hex digest for tool arguments.
func CanonicalArgsHash(args map[string]any) string {
	if args == nil {
		args = map[string]any{}
	}
	b, _ := json.Marshal(args)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ApprovalStore persists single-use approval tokens in an atomic 0600 JSON file.
type ApprovalStore struct {
	mu   sync.Mutex
	path string
	ttl  time.Duration
	now  func() time.Time
}

// NewApprovalStore creates an ApprovalStore backed by path (<DataDir>/approvals.json).
func NewApprovalStore(path string) *ApprovalStore {
	return &ApprovalStore{
		path: path,
		ttl:  DefaultApprovalTTL,
		now:  func() time.Time { return time.Now().UTC() },
	}
}

// WithTTL sets the expiration duration for pending and approved requests.
func (s *ApprovalStore) WithTTL(d time.Duration) *ApprovalStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d > 0 {
		s.ttl = d
	}
	return s
}

// WithClock overrides the clock function (useful for deterministic expiration tests).
func (s *ApprovalStore) WithClock(fn func() time.Time) *ApprovalStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fn != nil {
		s.now = fn
	}
	return s
}

// List returns all approval requests sorted newest first, marking expired items cleanly.
func (s *ApprovalStore) List() ([]ApprovalRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	now := s.now()
	records, changed := expireAndPruneLocked(records, now)
	if changed {
		if err := s.saveLocked(records); err != nil {
			return nil, err
		}
	}
	out := make([]ApprovalRequest, len(records))
	copy(out, records)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// RequestOrReuse returns an existing unexpired pending request for the exact (tool, args)
// pair, or creates and persists a new pending request with a single-use ID.
func (s *ApprovalStore) RequestOrReuse(tool, source string, args map[string]any, reason string) (*ApprovalRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	now := s.now()
	records, changed := expireAndPruneLocked(records, now)

	argsHash := CanonicalArgsHash(args)
	for i := range records {
		r := &records[i]
		if r.Status == ApprovalPending && r.Tool == tool && r.ArgsHash == argsHash && r.ExpiresAt.After(now) {
			if changed {
				_ = s.saveLocked(records)
			}
			cp := *r
			return &cp, nil
		}
	}

	id, err := newApprovalID()
	if err != nil {
		return nil, err
	}
	req := ApprovalRequest{
		ID:        id,
		Tool:      tool,
		Source:    source,
		Args:      cloneArgsMap(args),
		ArgsHash:  argsHash,
		Reason:    reason,
		Status:    ApprovalPending,
		CreatedAt: now,
		UpdatedAt: now,
		ExpiresAt: now.Add(s.ttl),
	}
	records = append(records, req)
	records, _ = expireAndPruneLocked(records, now)
	if err := s.saveLocked(records); err != nil {
		return nil, err
	}
	cp := req
	return &cp, nil
}

// Grant approves a pending request by ID and refreshes its expiration window.
func (s *ApprovalStore) Grant(id string) (*ApprovalRequest, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("approval id cannot be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	now := s.now()
	records, _ = expireAndPruneLocked(records, now)

	for i := range records {
		if records[i].ID != id {
			continue
		}
		switch records[i].Status {
		case ApprovalPending:
			records[i].Status = ApprovalApproved
			records[i].UpdatedAt = now
			records[i].ExpiresAt = now.Add(s.ttl)
			if err := s.saveLocked(records); err != nil {
				return nil, err
			}
			cp := records[i]
			return &cp, nil
		case ApprovalApproved:
			cp := records[i]
			return &cp, nil
		default:
			return nil, fmt.Errorf("approval %q cannot be granted (status: %s)", id, records[i].Status)
		}
	}
	return nil, fmt.Errorf("approval request %q not found", id)
}

// Deny rejects a pending or approved request by ID.
func (s *ApprovalStore) Deny(id string) (*ApprovalRequest, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("approval id cannot be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	now := s.now()
	records, _ = expireAndPruneLocked(records, now)

	for i := range records {
		if records[i].ID != id {
			continue
		}
		switch records[i].Status {
		case ApprovalPending, ApprovalApproved:
			records[i].Status = ApprovalDenied
			records[i].UpdatedAt = now
			if err := s.saveLocked(records); err != nil {
				return nil, err
			}
			cp := records[i]
			return &cp, nil
		case ApprovalDenied:
			cp := records[i]
			return &cp, nil
		default:
			return nil, fmt.Errorf("approval %q cannot be denied (status: %s)", id, records[i].Status)
		}
	}
	return nil, fmt.Errorf("approval request %q not found", id)
}

// ClearHistory removes denied, consumed, and expired approval records while preserving active
// pending and unconsumed approved requests. It returns the count of removed records.
func (s *ApprovalStore) ClearHistory() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.loadLocked()
	if err != nil {
		return 0, err
	}
	now := s.now()
	records, changed := expireAndPruneLocked(records, now)

	kept := make([]ApprovalRequest, 0, len(records))
	removed := 0
	for _, r := range records {
		if r.Status == ApprovalPending || r.Status == ApprovalApproved {
			kept = append(kept, r)
		} else {
			removed++
		}
	}
	if removed > 0 || changed {
		if err := s.saveLocked(kept); err != nil {
			return 0, err
		}
	}
	return removed, nil
}

// ConsumeApproved validates that id is approved, unexpired, and bound to (tool, argsHash),
// then marks it consumed so it cannot be replayed.
func (s *ApprovalStore) ConsumeApproved(id, tool, argsHash string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("approval token cannot be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	records, err := s.loadLocked()
	if err != nil {
		return err
	}
	now := s.now()
	records, changed := expireAndPruneLocked(records, now)

	for i := range records {
		if records[i].ID != id {
			continue
		}
		r := &records[i]
		if r.Tool != tool {
			if changed {
				_ = s.saveLocked(records)
			}
			return fmt.Errorf("approval token %q is bound to tool %q, not %q", id, r.Tool, tool)
		}
		if r.ArgsHash != argsHash {
			if changed {
				_ = s.saveLocked(records)
			}
			return fmt.Errorf("approval token %q arguments do not match approved request", id)
		}
		switch r.Status {
		case ApprovalApproved:
			r.Status = ApprovalConsumed
			r.UpdatedAt = now
			return s.saveLocked(records)
		case ApprovalPending:
			if changed {
				_ = s.saveLocked(records)
			}
			return fmt.Errorf("approval token %q is still pending host confirmation", id)
		case ApprovalDenied:
			if changed {
				_ = s.saveLocked(records)
			}
			return fmt.Errorf("approval token %q was denied by host", id)
		case ApprovalConsumed:
			if changed {
				_ = s.saveLocked(records)
			}
			return fmt.Errorf("approval token %q has already been used", id)
		case ApprovalExpired:
			if changed {
				_ = s.saveLocked(records)
			}
			return fmt.Errorf("approval token %q has expired", id)
		default:
			return fmt.Errorf("approval token %q has invalid status %q", id, r.Status)
		}
	}
	if changed {
		_ = s.saveLocked(records)
	}
	return fmt.Errorf("approval token %q not found", id)
}

func (s *ApprovalStore) loadLocked() ([]ApprovalRequest, error) {
	if strings.TrimSpace(s.path) == "" {
		return nil, fmt.Errorf("approval store path is empty")
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ApprovalRequest{}, nil
		}
		return nil, fmt.Errorf("read approvals %s: %w", s.path, err)
	}
	if len(data) == 0 {
		return []ApprovalRequest{}, nil
	}
	var records []ApprovalRequest
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("parse approvals %s: %w", s.path, err)
	}
	return records, nil
}

func (s *ApprovalStore) saveLocked(records []ApprovalRequest) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create approvals dir %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal approvals: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "approvals-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp approvals file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		cleanup()
		return fmt.Errorf("replace approvals %s: %w", s.path, err)
	}
	return nil
}

func expireAndPruneLocked(records []ApprovalRequest, now time.Time) ([]ApprovalRequest, bool) {
	changed := false
	for i := range records {
		if (records[i].Status == ApprovalPending || records[i].Status == ApprovalApproved) && !records[i].ExpiresAt.After(now) {
			records[i].Status = ApprovalExpired
			records[i].UpdatedAt = now
			changed = true
		}
	}
	if len(records) <= maxStoredApprovals {
		return records, changed
	}
	// Keep all active pending/approved items plus the most recent completed records up to cap.
	var active, done []ApprovalRequest
	for _, r := range records {
		if r.Status == ApprovalPending || r.Status == ApprovalApproved {
			active = append(active, r)
		} else {
			done = append(done, r)
		}
	}
	keepDone := maxStoredApprovals - len(active)
	if keepDone < 0 {
		keepDone = 0
	}
	if len(done) > keepDone {
		done = done[len(done)-keepDone:]
		changed = true
	}
	out := make([]ApprovalRequest, 0, len(active)+len(done))
	out = append(out, done...)
	out = append(out, active...)
	return out, changed
}

func newApprovalID() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "apr_" + hex.EncodeToString(b[:]), nil
}

func cloneArgsMap(args map[string]any) map[string]any {
	if args == nil {
		return nil
	}
	b, err := json.Marshal(args)
	if err != nil {
		return args
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return args
	}
	return out
}
