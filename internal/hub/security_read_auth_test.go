package hub

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	_ "modernc.org/sqlite"

	"github.com/realchendahuang/AgyMate/internal/config"
	"github.com/realchendahuang/AgyMate/internal/instances"
	"github.com/realchendahuang/AgyMate/internal/rpc"
	"github.com/realchendahuang/AgyMate/internal/telemetry"
)

func TestSecurityReadAuthAndCORSDefaultDeny(t *testing.T) {
	isolateHubTestEnv(t)
	cfg := config.DefaultConfig()
	cfg.Paths.ProfilesDir = t.TempDir()
	cfg.CDP.Enabled = false
	cfg.Colab.Enabled = false

	// Seed a minimal conversation summary DB so /api/conversation/export returns 200 when authenticated.
	gdir := t.TempDir()
	const testCID = "11111111-1111-1111-1111-111111111111"
	sumDB := filepath.Join(gdir, "conversation_summaries.db")
	con, err := sql.Open("sqlite", sumDB)
	if err != nil {
		t.Fatalf("open summary db: %v", err)
	}
	if _, err := con.Exec(`
		CREATE TABLE conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			parent_conversation_id TEXT,
			title TEXT,
			workspace_uris TEXT,
			status TEXT,
			step_count INTEGER,
			last_modified_time TEXT
		);
	`); err != nil {
		con.Close()
		t.Fatalf("create summary table: %v", err)
	}
	if _, err := con.Exec(
		`INSERT INTO conversation_summaries VALUES(?, '', 'Auth Test Conversation', '["file:///tmp/demo"]', 'IDLE', 1, ?)`,
		testCID, time.Now().Format(time.RFC3339),
	); err != nil {
		con.Close()
		t.Fatalf("insert summary row: %v", err)
	}
	con.Close()

	srv := NewServer(cfg, fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html><head></head><body>ok</body></html>")},
		"app.js":     &fstest.MapFile{Data: []byte("console.log('ok');")},
	})
	srv.mu.Lock()
	srv.instList = []instances.Instance{{ID: "main", Kind: instances.KindMain, GeminiDirs: []string{gdir}}}
	srv.lastPollAt = time.Now().Unix()
	srv.mu.Unlock()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	client := &http.Client{Timeout: 5 * time.Second}

	sensitivePaths := []string{
		"/api/sessions",
		"/api/conversation?cascadeId=11111111-1111-1111-1111-111111111111",
		"/api/conversation/export?cascadeId=11111111-1111-1111-1111-111111111111",
		"/api/telemetry",
		"/api/dock",
		"/api/config",
		"/api/doctor",
		"/api/perks",
		"/api/colab",
		"/api/overview",
	}

	untrustedOrigins := []string{
		"",
		"http://localhost:3000",
		"file://",
		"null",
	}

	// 1. All sensitive GET endpoints without a token MUST return 401 and NO Access-Control-Allow-Origin.
	for _, p := range sensitivePaths {
		for _, origin := range untrustedOrigins {
			req, err := http.NewRequest(http.MethodGet, ts.URL+p, nil)
			if err != nil {
				t.Fatalf("NewRequest(%s): %v", p, err)
			}
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("GET %s (Origin=%q) failed: %v", p, origin, err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("unauthenticated GET %s (Origin=%q): got status %d, want 401", p, origin, resp.StatusCode)
			}
			if acao := resp.Header.Get("Access-Control-Allow-Origin"); acao != "" {
				t.Errorf("unauthenticated GET %s (Origin=%q): must not emit ACAO, got %q", p, origin, acao)
			}
		}
	}

	// 2. Trusted cross-origin clients (e.g. Antigravity CDP HUD) get preflight OPTIONS + 200 with X-AgyMate-Token.
	trustedOrigins := []string{
		"vscode-webview://agymate-hud",
		"antigravity://main",
	}
	for _, origin := range trustedOrigins {
		optReq, err := http.NewRequest(http.MethodOptions, ts.URL+"/api/conversation", nil)
		if err != nil {
			t.Fatalf("NewRequest OPTIONS: %v", err)
		}
		optReq.Header.Set("Origin", origin)
		optReq.Header.Set("Access-Control-Request-Method", "GET")
		optReq.Header.Set("Access-Control-Request-Headers", "X-AgyMate-Token")
		optResp, err := client.Do(optReq)
		if err != nil {
			t.Fatalf("OPTIONS /api/conversation (Origin=%q): %v", origin, err)
		}
		optResp.Body.Close()
		if optResp.StatusCode != http.StatusNoContent {
			t.Errorf("OPTIONS /api/conversation (Origin=%q): got %d, want 204", origin, optResp.StatusCode)
		}
		if acao := optResp.Header.Get("Access-Control-Allow-Origin"); acao != origin {
			t.Errorf("OPTIONS /api/conversation (Origin=%q): got ACAO=%q, want %q", origin, acao, origin)
		}
		if acah := optResp.Header.Get("Access-Control-Allow-Headers"); !strings.Contains(acah, "X-AgyMate-Token") {
			t.Errorf("OPTIONS /api/conversation (Origin=%q): ACAH %q missing X-AgyMate-Token", origin, acah)
		}

		for _, p := range sensitivePaths {
			req, err := http.NewRequest(http.MethodGet, ts.URL+p, nil)
			if err != nil {
				t.Fatalf("NewRequest authed GET %s: %v", p, err)
			}
			req.Header.Set("Origin", origin)
			req.Header.Set("X-AgyMate-Token", srv.AuthToken())
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("authed GET %s (Origin=%q) failed: %v", p, origin, err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("authed GET %s (Origin=%q): got status %d, want 200", p, origin, resp.StatusCode)
			}
			if acao := resp.Header.Get("Access-Control-Allow-Origin"); acao != origin {
				t.Errorf("authed GET %s (Origin=%q): got ACAO=%q, want %q", p, origin, acao, origin)
			}
		}
	}

	// 3. Bearer token also satisfies read auth.
	bearerReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/sessions", nil)
	bearerReq.Header.Set("Authorization", "Bearer "+srv.AuthToken())
	bearerResp, err := client.Do(bearerReq)
	if err != nil {
		t.Fatalf("Bearer GET /api/sessions: %v", err)
	}
	bearerResp.Body.Close()
	if bearerResp.StatusCode != http.StatusOK {
		t.Errorf("Bearer GET /api/sessions: got %d, want 200", bearerResp.StatusCode)
	}

	// 4. Public endpoints (/api/health and static assets) remain accessible without token.
	healthResp, err := http.Get(ts.URL + "/api/health")
	if err != nil {
		t.Fatalf("GET /api/health: %v", err)
	}
	healthResp.Body.Close()
	if healthResp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/health without token: got %d, want 200", healthResp.StatusCode)
	}

	staticResp, err := http.Get(ts.URL + "/app.js")
	if err != nil {
		t.Fatalf("GET /app.js: %v", err)
	}
	staticResp.Body.Close()
	if staticResp.StatusCode != http.StatusOK {
		t.Errorf("GET /app.js without token: got %d, want 200", staticResp.StatusCode)
	}

	// 5. buildHUDData injects the local Hub auth token for trusted CDP HUD windows.
	hd := srv.buildHUDData(
		instances.Instance{ID: "main", Running: true},
		rpc.InstanceSnapshot{},
		telemetry.InstAggregate{},
		nil,
		nil,
		srv.colabCollector.Last(),
		cfg,
		time.Now(),
	)
	if hd == nil || hd.HubToken != srv.AuthToken() || hd.HubToken == "" {
		t.Fatalf("expected buildHUDData to populate HubToken=%q, got %+v", srv.AuthToken(), hd)
	}
}
