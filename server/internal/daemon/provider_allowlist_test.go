package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseAllowedProviders(t *testing.T) {
	allowed, err := parseAllowedProviders(" codex , claude ")
	if err != nil {
		t.Fatalf("parseAllowedProviders: %v", err)
	}
	if len(allowed) != 2 || !allowed["claude"] || !allowed["codex"] {
		t.Fatalf("allowed = %v, want claude and codex", allowed)
	}
	for _, value := range []string{"", "  ", "claude,", "claude,unknown-provider", "claude,codex,claude"} {
		if _, err := parseAllowedProviders(value); err == nil {
			t.Errorf("parseAllowedProviders(%q) accepted an invalid value", value)
		}
	}
}

func TestFilterAllowedAgents(t *testing.T) {
	agents := map[string]AgentEntry{
		"claude":   {Path: "/fake/claude"},
		"codex":    {Path: "/fake/codex"},
		"opencode": {Path: "/fake/opencode"},
	}
	kept, dropped := filterAllowedAgents(agents, nil)
	if len(kept) != 3 || len(dropped) != 0 {
		t.Fatalf("unset allowlist changed discovery: kept=%v dropped=%v", kept, dropped)
	}
	kept, dropped = filterAllowedAgents(agents, map[string]bool{"claude": true, "codex": true})
	if len(kept) != 2 || kept["claude"].Path != "/fake/claude" || kept["codex"].Path != "/fake/codex" {
		t.Fatalf("kept = %v, want claude and codex", kept)
	}
	if strings.Join(dropped, ",") != "opencode" {
		t.Fatalf("dropped = %v, want [opencode]", dropped)
	}
	if len(agents) != 3 {
		t.Fatal("filter mutated the probe result")
	}
}

func TestLoadConfig_AllowedProviders(t *testing.T) {
	stubAgentProbe(t, map[string]AgentEntry{
		"claude":   {Path: "/fake/claude"},
		"codex":    {Path: "/fake/codex"},
		"opencode": {Path: "/fake/opencode"},
	})
	redirectTestHome(t, t.TempDir())
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "missing-shell"))
	overrides := Overrides{ServerURL: "http://localhost:0", WorkspacesRoot: t.TempDir()}

	cfg, err := LoadConfig(overrides)
	if err != nil {
		t.Fatalf("LoadConfig without allowlist: %v", err)
	}
	if cfg.AllowedProviders != nil || len(cfg.Agents) != 3 {
		t.Fatalf("unset allowlist changed config: allowed=%v agents=%v", cfg.AllowedProviders, cfg.Agents)
	}

	t.Setenv(allowedProvidersEnv, "claude,codex")
	cfg, err = LoadConfig(overrides)
	if err != nil {
		t.Fatalf("LoadConfig with allowlist: %v", err)
	}
	if _, ok := cfg.Agents["opencode"]; ok || len(cfg.Agents) != 2 {
		t.Fatalf("agents = %v, want only claude and codex", cfg.Agents)
	}

	t.Setenv(allowedProvidersEnv, "claude,not-a-provider")
	if _, err := LoadConfig(overrides); err == nil || !strings.Contains(err.Error(), allowedProvidersEnv) {
		t.Fatalf("invalid allowlist err = %v, want a %s error", err, allowedProvidersEnv)
	}

	t.Setenv(allowedProvidersEnv, "")
	if _, err := LoadConfig(overrides); err == nil {
		t.Fatal("empty allowlist accepted")
	}

	t.Setenv(allowedProvidersEnv, "kimi")
	if _, err := LoadConfig(overrides); err == nil {
		t.Fatal("allowlist that leaves no agents accepted")
	}
}

func TestRefreshAgentAvailability_SkipsDisallowedProvider(t *testing.T) {
	d := New(Config{
		Agents:           map[string]AgentEntry{"claude": {Path: "/fake/claude"}},
		AllowedProviders: map[string]bool{"claude": true, "codex": true},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	stubAgentProbe(t, map[string]AgentEntry{
		"claude":   {Path: "/fake/claude"},
		"codex":    {Path: "/fake/codex"},
		"opencode": {Path: "/fake/opencode"},
	})

	gained := d.refreshAgentAvailability()
	if strings.Join(gained, ",") != "codex" {
		t.Fatalf("gained = %v, want [codex]", gained)
	}
	if _, ok := d.agents()["opencode"]; ok {
		t.Fatal("disallowed provider published after refresh")
	}
}

func TestRegisterRuntimes_DropsDisallowedProviders(t *testing.T) {
	fx := newBatchFixture(t)
	stubLookPath(t, map[string]string{
		"company-claude":   "/opt/bin/company-claude",
		"company-opencode": "/opt/bin/company-opencode",
	})
	d := fx.daemon
	d.cfg.AllowedProviders = map[string]bool{"claude": true, "codex": true}
	fx.profiles["workspace"] = []RuntimeProfile{
		{ID: "prof-claude", WorkspaceID: "workspace", DisplayName: "Company Claude", ProtocolFamily: "claude", CommandName: "company-claude", Visibility: "workspace", Enabled: true},
		{ID: "prof-opencode", WorkspaceID: "workspace", DisplayName: "Company OpenCode", ProtocolFamily: "opencode", CommandName: "company-opencode", Visibility: "workspace", Enabled: true},
	}

	response, _, err := d.registerRuntimesForWorkspaceBatchLocked(context.Background(), "workspace", []map[string]string{
		{"type": "claude", "version": "9.9.9", "name": "Claude"},
		{"type": "opencode", "version": "9.9.9", "name": "OpenCode"},
	})
	if err != nil || response == nil {
		t.Fatalf("registration failed: %+v %v", response, err)
	}
	types, calls := fx.registrationFor("workspace")
	sort.Strings(types)
	if calls != 1 || strings.Join(types, ",") != "claude,claude" {
		t.Fatalf("registered %v in %d calls, want the built-in and custom Claude only", types, calls)
	}
	if n := fx.probeCount("/opt/bin/company-opencode"); n != 0 {
		t.Fatalf("disallowed custom profile executed %d version probes", n)
	}
	d.mu.Lock()
	_, recorded := d.profileLaunchSpecs["prof-opencode"]
	d.mu.Unlock()
	if recorded {
		t.Fatal("disallowed custom profile launch spec recorded")
	}
	if fx.probeCount("/opt/bin/company-claude") == 0 {
		t.Fatal("allowed custom profile was not probed; the fixture no longer exercises the probe path")
	}

	_, _, err = d.registerRuntimesForWorkspaceBatchLocked(context.Background(), "workspace-empty", []map[string]string{
		{"type": "opencode", "version": "9.9.9", "name": "OpenCode"},
	})
	if !errors.Is(err, ErrNoRuntimesToRegister) {
		t.Fatalf("disallowed-only registration err = %v, want ErrNoRuntimesToRegister", err)
	}
}

func TestBundleReadOnlyWithAllowedProvidersIntersects(t *testing.T) {
	d := New(Config{
		BundleReadOnly:    true,
		BundleWorkspaceID: "workspace",
		WorkspacesRoot:    t.TempDir(),
		AllowedProviders:  map[string]bool{"codex": true},
	}, slog.Default())
	d.client = NewClient("https://fixture.invalid")
	d.client.client.Transport = startTaskTransport(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("provider outside the intersection reached registration: %s", r.URL.Path)
		return nil, nil
	})
	response, _, err := d.registerRuntimesForWorkspaceBatchLocked(context.Background(), "workspace", []map[string]string{
		{"type": "claude", "version": "9.9.9", "name": "Claude"},
	})
	if !errors.Is(err, ErrNoRuntimesToRegister) || response != nil {
		t.Fatalf("registration=%+v err=%v", response, err)
	}
}

func TestAllowedProvidersTaskGate(t *testing.T) {
	var failBody atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.HasSuffix(req.URL.Path, "/fail") {
			t.Errorf("unexpected daemon call: %s %s", req.Method, req.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(req.Body).Decode(&body)
		failBody.Store(body)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	d := &Daemon{
		cfg:                Config{AllowedProviders: map[string]bool{"claude": true, "codex": true}},
		client:             NewClient(srv.URL),
		logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		runtimeIndex:       map[string]Runtime{"rt-1": {ID: "rt-1", Provider: "opencode"}},
		cancelPollInterval: time.Hour,
	}
	d.runner = taskRunnerFunc(func(context.Context, Task, string, int, *slog.Logger) (TaskResult, error) {
		t.Error("runner ran for a disallowed provider")
		return TaskResult{}, nil
	})

	d.handleTask(context.Background(), Task{ID: "task-disallowed", RuntimeID: "rt-1"}, newTestTaskSlot(0))
	body, _ := failBody.Load().(map[string]any)
	if body == nil {
		t.Fatal("disallowed task was never reported as failed")
	}
	if message, _ := body["error"].(string); !strings.Contains(message, "not allowed") {
		t.Errorf("fail body = %v, want the provider policy error", body)
	}

	if _, err := d.runTask(context.Background(), Task{ID: "task-direct"}, "opencode", 0, d.logger); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("runTask err = %v, want the provider policy error", err)
	}
	if err := d.validateAllowedProvider("claude"); err != nil {
		t.Fatalf("allowed provider rejected: %v", err)
	}
	d.cfg.AllowedProviders = nil
	if err := d.validateAllowedProvider("opencode"); err != nil {
		t.Fatalf("unset allowlist rejected a provider: %v", err)
	}
}

func TestHealth_ReportsAllowedProviders(t *testing.T) {
	read := func(d *Daemon) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		d.healthHandler(time.Now())(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode health: %v", err)
		}
		return body
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	unset := read(New(Config{Agents: map[string]AgentEntry{"claude": {Path: "/fake/claude"}}}, logger))
	if _, ok := unset["allowed_providers"]; ok {
		t.Fatalf("allowed_providers present without an allowlist: %v", unset["allowed_providers"])
	}

	set := read(New(Config{
		Agents:           map[string]AgentEntry{"claude": {Path: "/fake/claude"}},
		AllowedProviders: map[string]bool{"codex": true, "claude": true},
	}, logger))
	got, _ := set["allowed_providers"].([]any)
	if len(got) != 2 || got[0] != "claude" || got[1] != "codex" {
		t.Fatalf("allowed_providers = %v, want [claude codex]", set["allowed_providers"])
	}
}
