package audit

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoggerRecordTailAndSummarize(t *testing.T) {
	// Missing file returns empty summary cleanly.
	missing := New(filepath.Join(t.TempDir(), "missing.jsonl"))
	emptySum, err := missing.Summarize("7d")
	if err != nil {
		t.Fatalf("Summarize missing failed: %v", err)
	}
	if emptySum.TotalCalls != 0 || len(emptySum.Buckets) != 7 || len(emptySum.TopTools) != 0 || len(emptySum.Recent) != 0 {
		t.Fatalf("unexpected empty summary: %+v", emptySum)
	}

	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	l := New(logPath)
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

	samples := []Entry{
		{Timestamp: now.Add(-12 * 24 * time.Hour), Tool: "old_tool", Source: "mcp:fs", Status: "ok", DurationMs: 50},
		{Timestamp: now.Add(-48 * time.Hour), Tool: "fs_read", Source: "mcp:fs", Status: "ok", DurationMs: 20},
		{Timestamp: now.Add(-3 * time.Hour), Tool: "fs_read", Source: "mcp:fs", Status: "ok", DurationMs: 40},
		{Timestamp: now.Add(-2 * time.Hour), Tool: "gh_issue", Source: "mcp:github", Status: "denied", DurationMs: 10},
		{Timestamp: now.Add(-1 * time.Hour), Tool: "gh_issue", Source: "mcp:github", Status: "error", DurationMs: 30, Error: "rate limited"},
	}
	for _, s := range samples {
		if err := l.Record(s); err != nil {
			t.Fatalf("Record failed: %v", err)
		}
	}

	tailed, err := l.Tail(3)
	if err != nil || len(tailed) != 3 {
		t.Fatalf("Tail(3) = %d, err=%v", len(tailed), err)
	}

	sum7d, err := l.summarizeAt("7d", now)
	if err != nil {
		t.Fatalf("summarizeAt(7d) failed: %v", err)
	}
	if sum7d.TotalCalls != 4 || sum7d.OKCalls != 2 || sum7d.DeniedCalls != 1 || sum7d.ErrorCalls != 1 {
		t.Fatalf("unexpected 7d counts: %+v", sum7d)
	}
	if sum7d.AvgDurationMs != 25 {
		t.Fatalf("AvgDurationMs = %d, want 25", sum7d.AvgDurationMs)
	}
	if len(sum7d.TopTools) != 2 || sum7d.TopTools[0].Tool != "fs_read" || sum7d.TopTools[0].Calls != 2 {
		t.Fatalf("unexpected 7d TopTools: %+v", sum7d.TopTools)
	}
	if len(sum7d.Recent) != 4 || sum7d.Recent[0].Tool != "gh_issue" {
		t.Fatalf("unexpected 7d Recent order: %+v", sum7d.Recent)
	}

	sum24h, err := l.summarizeAt("24h", now)
	if err != nil {
		t.Fatalf("summarizeAt(24h) failed: %v", err)
	}
	if sum24h.TotalCalls != 3 || len(sum24h.Buckets) != 24 {
		t.Fatalf("unexpected 24h summary: total=%d buckets=%d", sum24h.TotalCalls, len(sum24h.Buckets))
	}

	sumAll, err := l.summarizeAt("all", now)
	if err != nil {
		t.Fatalf("summarizeAt(all) failed: %v", err)
	}
	if sumAll.TotalCalls != 5 || len(sumAll.TopTools) != 3 {
		t.Fatalf("unexpected all summary: total=%d tools=%d", sumAll.TotalCalls, len(sumAll.TopTools))
	}
}
