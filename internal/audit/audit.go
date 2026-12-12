package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Entry records a single tool invocation through amb.
type Entry struct {
	Timestamp  time.Time      `json:"timestamp"`
	Tool       string         `json:"tool"`
	Source     string         `json:"source"`
	Status     string         `json:"status"` // "ok", "denied", "approval_required", "error", "unavailable"
	DurationMs int64          `json:"duration_ms"`
	Args       map[string]any `json:"args,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// Logger appends JSONL entries to a local audit log file.
type Logger struct {
	mu   sync.Mutex
	path string
}

// New creates a Logger writing to path.
func New(path string) *Logger {
	return &Logger{path: path}
}

// Record writes one audit entry as a JSON line.
func (l *Logger) Record(e Entry) error {
	if l == nil || l.path == "" {
		return nil
	}
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	return err
}

// Tail returns up to the last n entries from the audit log.
func (l *Logger) Tail(n int) ([]Entry, error) {
	if l == nil || l.path == "" || n <= 0 {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	f, err := os.Open(l.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Entry{}, nil
		}
		return nil, err
	}
	defer f.Close()

	var all []Entry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err == nil {
			all = append(all, e)
		}
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all, sc.Err()
}

// UsageBucket holds tool-call counts for a single time interval.
type UsageBucket struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Total  int    `json:"total"`
	OK     int    `json:"ok"`
	Errors int    `json:"errors"`
}

// ToolUsageStat aggregates usage metrics for one tool name.
type ToolUsageStat struct {
	Tool          string    `json:"tool"`
	Source        string    `json:"source"`
	Calls         int       `json:"calls"`
	OK            int       `json:"ok"`
	Errors        int       `json:"errors"`
	Denied        int       `json:"denied"`
	AvgDurationMs int64     `json:"avg_duration_ms"`
	LastUsed      time.Time `json:"last_used"`
}

// UsageSummary summarizes local amb tool-call activity from audit.jsonl.
type UsageSummary struct {
	Range         string          `json:"range"`
	TotalCalls    int             `json:"total_calls"`
	OKCalls       int             `json:"ok_calls"`
	ErrorCalls    int             `json:"error_calls"`
	DeniedCalls   int             `json:"denied_calls"`
	AvgDurationMs int64           `json:"avg_duration_ms"`
	Buckets       []UsageBucket   `json:"buckets"`
	TopTools      []ToolUsageStat `json:"top_tools"`
	Recent        []Entry         `json:"recent"`
}

// Summarize aggregates recorded audit entries over rangeKey ("24h", "7d", "30d", or "all").
func (l *Logger) Summarize(rangeKey string) (*UsageSummary, error) {
	return l.summarizeAt(rangeKey, time.Now().UTC())
}

func (l *Logger) summarizeAt(rangeKey string, now time.Time) (*UsageSummary, error) {
	now = now.UTC()
	rk := normalizeUsageRange(rangeKey)

	summary := &UsageSummary{
		Range:    rk,
		Buckets:  []UsageBucket{},
		TopTools: []ToolUsageStat{},
		Recent:   []Entry{},
	}

	entries, err := l.readAll()
	if err != nil {
		return nil, err
	}

	var cutoff time.Time
	switch rk {
	case "24h":
		cutoff = now.Add(-24 * time.Hour)
	case "7d":
		cutoff = now.Add(-7 * 24 * time.Hour)
	case "30d":
		cutoff = now.Add(-30 * 24 * time.Hour)
	}

	filtered := make([]Entry, 0, len(entries))
	for _, e := range entries {
		ts := e.Timestamp.UTC()
		if !cutoff.IsZero() && ts.Before(cutoff) {
			continue
		}
		filtered = append(filtered, e)
	}

	buckets, bucketIndexFor := buildUsageBuckets(rk, now, filtered)

	type toolAccum struct {
		stat       ToolUsageStat
		durationMs int64
	}
	byTool := make(map[string]*toolAccum)
	var totalDuration int64

	for _, e := range filtered {
		ts := e.Timestamp.UTC()
		summary.TotalCalls++
		totalDuration += e.DurationMs

		isOK := e.Status == "ok"
		isDenied := e.Status == "denied" || e.Status == "approval_required"
		if isOK {
			summary.OKCalls++
		} else if isDenied {
			summary.DeniedCalls++
		} else {
			summary.ErrorCalls++
		}

		if idx := bucketIndexFor(ts); idx >= 0 && idx < len(buckets) {
			buckets[idx].Total++
			if isOK {
				buckets[idx].OK++
			} else {
				buckets[idx].Errors++
			}
		}

		acc, ok := byTool[e.Tool]
		if !ok {
			acc = &toolAccum{
				stat: ToolUsageStat{
					Tool:   e.Tool,
					Source: e.Source,
				},
			}
			byTool[e.Tool] = acc
		}
		if acc.stat.Source == "" && e.Source != "" {
			acc.stat.Source = e.Source
		}
		acc.stat.Calls++
		acc.durationMs += e.DurationMs
		if isOK {
			acc.stat.OK++
		} else if isDenied {
			acc.stat.Denied++
		} else {
			acc.stat.Errors++
		}
		if ts.After(acc.stat.LastUsed) {
			acc.stat.LastUsed = ts
		}
	}

	if summary.TotalCalls > 0 {
		summary.AvgDurationMs = totalDuration / int64(summary.TotalCalls)
	}

	top := make([]ToolUsageStat, 0, len(byTool))
	for _, acc := range byTool {
		if acc.stat.Calls > 0 {
			acc.stat.AvgDurationMs = acc.durationMs / int64(acc.stat.Calls)
		}
		top = append(top, acc.stat)
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].Calls != top[j].Calls {
			return top[i].Calls > top[j].Calls
		}
		return top[i].Tool < top[j].Tool
	})
	if len(top) > 25 {
		top = top[:25]
	}

	recentCount := len(filtered)
	if recentCount > 40 {
		recentCount = 40
	}
	recent := make([]Entry, 0, recentCount)
	for i := len(filtered) - 1; i >= 0 && len(recent) < 40; i-- {
		recent = append(recent, filtered[i])
	}

	summary.Buckets = buckets
	summary.TopTools = top
	summary.Recent = recent
	return summary, nil
}

func (l *Logger) readAll() ([]Entry, error) {
	if l == nil || l.path == "" {
		return []Entry{}, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	f, err := os.Open(l.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Entry{}, nil
		}
		return nil, err
	}
	defer f.Close()

	var all []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err == nil {
			all = append(all, e)
		}
	}
	return all, sc.Err()
}

func normalizeUsageRange(rangeKey string) string {
	switch strings.ToLower(strings.TrimSpace(rangeKey)) {
	case "24h":
		return "24h"
	case "30d":
		return "30d"
	case "all":
		return "all"
	default:
		return "7d"
	}
}

func buildUsageBuckets(rangeKey string, now time.Time, entries []Entry) ([]UsageBucket, func(time.Time) int) {
	if rangeKey == "24h" {
		endHour := now.UTC().Truncate(time.Hour)
		startHour := endHour.Add(-23 * time.Hour)
		buckets := make([]UsageBucket, 24)
		indexByKey := make(map[string]int, 24)
		for i := 0; i < 24; i++ {
			t := startHour.Add(time.Duration(i) * time.Hour)
			key := t.Format("2006-01-02T15")
			buckets[i] = UsageBucket{
				Key:   key,
				Label: t.Format("15:00"),
			}
			indexByKey[key] = i
		}
		return buckets, func(ts time.Time) int {
			if idx, ok := indexByKey[ts.UTC().Format("2006-01-02T15")]; ok {
				return idx
			}
			return -1
		}
	}

	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var days int
	var startDay time.Time
	stepDays := 1

	switch rangeKey {
	case "7d":
		days = 7
		startDay = today.AddDate(0, 0, -6)
	case "30d":
		days = 30
		startDay = today.AddDate(0, 0, -29)
	case "all":
		if len(entries) == 0 {
			days = 7
			startDay = today.AddDate(0, 0, -6)
		} else {
			earliest := entries[0].Timestamp.UTC()
			for _, e := range entries[1:] {
				if ts := e.Timestamp.UTC(); ts.Before(earliest) {
					earliest = ts
				}
			}
			earliestDay := time.Date(earliest.Year(), earliest.Month(), earliest.Day(), 0, 0, 0, 0, time.UTC)
			if earliestDay.After(today) {
				earliestDay = today
			}
			spanDays := int(today.Sub(earliestDay)/(24*time.Hour)) + 1
			if spanDays <= 14 {
				days = spanDays
				startDay = earliestDay
			} else {
				stepDays = (spanDays + 13) / 14
				days = (spanDays + stepDays - 1) / stepDays
				startDay = earliestDay
			}
		}
	}

	buckets := make([]UsageBucket, days)
	for i := 0; i < days; i++ {
		t := startDay.AddDate(0, 0, i*stepDays)
		buckets[i] = UsageBucket{
			Key:   t.Format("2006-01-02"),
			Label: t.Format("Jan 2"),
		}
	}
	return buckets, func(ts time.Time) int {
		day := time.Date(ts.Year(), ts.Month(), ts.Day(), 0, 0, 0, 0, time.UTC)
		diff := int(day.Sub(startDay) / (24 * time.Hour))
		if diff < 0 {
			return -1
		}
		idx := diff / stepDays
		if idx < 0 || idx >= len(buckets) {
			return -1
		}
		return idx
	}
}
