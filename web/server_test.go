package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

func TestValidateLoopbackHost(t *testing.T) {
	if err := ValidateLoopbackHost("127.0.0.1"); err != nil {
		t.Fatalf("expected 127.0.0.1 allowed, got %v", err)
	}
	if err := ValidateLoopbackHost("localhost"); err != nil {
		t.Fatalf("expected localhost allowed, got %v", err)
	}
	if err := ValidateLoopbackHost("0.0.0.0"); err == nil {
		t.Fatalf("expected 0.0.0.0 to be rejected")
	}
}

func TestAPIRequiresBearerToken(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	h := NewHandler(p, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), "test-token", nil)

	// Without token -> 401.
	req := httptest.NewRequest(http.MethodGet, "/api/env", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// With valid token -> 200.
	req2 := httptest.NewRequest(http.MethodGet, "/api/env", nil)
	req2.Header.Set("Authorization", "Bearer test-token")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d", rec2.Code)
	}

	// Embedded design system assets are served.
	for _, asset := range []string{"/", "/styles/design-system.css", "/scripts/ui-primitives.js"} {
		aReq := httptest.NewRequest(http.MethodGet, asset, nil)
		aRec := httptest.NewRecorder()
		h.ServeHTTP(aRec, aReq)
		if aRec.Code != http.StatusOK || aRec.Body.Len() == 0 {
			t.Fatalf("asset %s failed: code=%d len=%d", asset, aRec.Code, aRec.Body.Len())
		}
	}

	// Doctor endpoint requires auth and returns 200 with token.
	docReq := httptest.NewRequest(http.MethodGet, "/api/doctor", nil)
	docReq.Header.Set("Authorization", "Bearer test-token")
	docRec := httptest.NewRecorder()
	h.ServeHTTP(docRec, docReq)
	if docRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/doctor, got %d", docRec.Code)
	}
}
