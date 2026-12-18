package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/pkg/agent"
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
	d.cfg.Agents = map[string]AgentEntry{"claude": {Path: "/opt/bin/company-claude"}}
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

func TestRegisterRuntimes_AllowlistRequiresPinnedProfileExecutable(t *testing.T) {
	var probed []string
	origDetect := detectAgentVersion
	detectAgentVersion = func(_ context.Context, cmd agent.Command) (string, error) {
		probed = append(probed, cmd.Path)
		return "9.9.9", nil
	}
	t.Cleanup(func() { detectAgentVersion = origDetect })
	stubLookPath(t, map[string]string{
		"claude":         "/opt/bin/claude",
		"company-claude": "/opt/bin/company-claude",
	})
	stubResolveProfileOverridePath(t, map[string]string{"/opt/bin/other-claude": "/opt/bin/other-claude"})

	fx := newProfileRegisterFixture(t, []RuntimeProfile{
		{ID: "prof-pinned", WorkspaceID: "ws-1", DisplayName: "Pinned Claude", ProtocolFamily: "claude", CommandName: "claude", Enabled: true},
		{ID: "prof-other", WorkspaceID: "ws-1", DisplayName: "Other Claude", ProtocolFamily: "claude", CommandName: "company-claude", Enabled: true},
		{ID: "prof-override", WorkspaceID: "ws-1", DisplayName: "Override Claude", ProtocolFamily: "claude", CommandName: "claude", Enabled: true},
	}, http.StatusOK)
	d := fx.daemon
	d.cfg.Agents = map[string]AgentEntry{"claude": {Path: "/opt/bin/claude"}}
	d.cfg.AllowedProviders = map[string]bool{"claude": true, "codex": true}
	d.cfg.ProfileCommandOverrides = map[string]string{"prof-override": "/opt/bin/other-claude"}

	if _, _, _, err := d.registerRuntimesForWorkspaceLocked(context.Background(), "ws-1"); err != nil {
		t.Fatalf("registerRuntimesForWorkspace: %v", err)
	}

	for _, path := range probed {
		if path != "/opt/bin/claude" {
			t.Errorf("probed %q; only the pinned executable may run", path)
		}
	}
	if len(probed) == 0 {
		t.Fatal("pinned executable was never probed; the fixture no longer exercises the probe path")
	}
	d.mu.Lock()
	pinned := d.profileLaunchSpecs["prof-pinned"].path
	_, otherRecorded := d.profileLaunchSpecs["prof-other"]
	_, overrideRecorded := d.profileLaunchSpecs["prof-override"]
	d.mu.Unlock()
	if pinned != "/opt/bin/claude" || otherRecorded || overrideRecorded {
		t.Fatalf("launch specs: pinned=%q other=%v override=%v", pinned, otherRecorded, overrideRecorded)
	}
	var registered []string
	for _, rt := range fx.sentRuntimes {
		if id, _ := rt["profile_id"].(string); id != "" {
			registered = append(registered, id)
		}
	}
	if strings.Join(registered, ",") != "prof-pinned" {
		t.Fatalf("registered profiles %v, want [prof-pinned]", registered)
	}
	failed := map[string]string{}
	for _, f := range fx.sentFailures {
		id, _ := f["profile_id"].(string)
		reason, _ := f["reason"].(string)
		failed[id] = reason
	}
	for _, id := range []string{"prof-other", "prof-override"} {
		if !strings.Contains(failed[id], "executable does not match the allowed provider") {
			t.Errorf("failed_profiles[%s] = %q, want the executable mismatch reason", id, failed[id])
		}
	}
}

func TestRunTask_RefusesProfileLaunchSpecOffPinnedExecutable(t *testing.T) {
	d := &Daemon{
		cfg: Config{
			Agents:           map[string]AgentEntry{"claude": {Path: "/opt/bin/claude"}},
			AllowedProviders: map[string]bool{"claude": true, "codex": true},
		},
		logger:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		workspaces:         make(map[string]*workspaceState),
		runtimeIndex:       map[string]Runtime{"rt-1": {ID: "rt-1", Provider: "claude", ProfileID: "prof-1"}},
		profileLaunchSpecs: map[string]profileLaunchSpec{"prof-1": {path: "/opt/bin/old-claude"}},
	}
	task := Task{ID: "task-stale", RuntimeID: "rt-1", WorkspaceID: "ws-1", AgentID: "agent-1", Agent: &AgentData{ID: "agent-1"}}
	if _, err := d.runTask(context.Background(), task, "claude", 0, d.logger); err == nil || !strings.Contains(err.Error(), "executable does not match the allowed provider") {
		t.Fatalf("runTask err = %v, want the executable mismatch refusal", err)
	}

	if path, ok := d.allowedProfileExecutable("claude", "/opt/bin/claude"); !ok || path != "/opt/bin/claude" {
		t.Fatalf("pinned executable = %q %v, want accepted", path, ok)
	}
	d.cfg.AllowedProviders = nil
	if path, ok := d.allowedProfileExecutable("claude", "/opt/bin/old-claude"); !ok || path != "/opt/bin/old-claude" {
		t.Fatalf("unset allowlist returned %q %v, want the path unchanged", path, ok)
	}
}

func TestRegisterRuntimes_AllowlistAcceptsSymlinkToPinnedExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows discovery pins the absolute path without resolving symlinks")
	}
	dir := t.TempDir()
	writeExecutable := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	writeExecutable(filepath.Join(dir, "real", "claude"))
	writeExecutable(filepath.Join(dir, "other", "claude"))
	link(filepath.Join(dir, "real", "claude"), filepath.Join(dir, "bin", "claude"))
	link(filepath.Join(dir, "other", "claude"), filepath.Join(dir, "bin", "company-claude"))
	pinned := discoveredExecutablePath(filepath.Join(dir, "bin", "claude"))
	if pinned == filepath.Join(dir, "bin", "claude") {
		t.Fatalf("discovery did not resolve the symlink: %q", pinned)
	}

	var probed []string
	origDetect := detectAgentVersion
	detectAgentVersion = func(_ context.Context, cmd agent.Command) (string, error) {
		probed = append(probed, cmd.Path)
		return "9.9.9", nil
	}
	t.Cleanup(func() { detectAgentVersion = origDetect })
	stubLookPath(t, map[string]string{
		"claude":         filepath.Join(dir, "bin", "claude"),
		"company-claude": filepath.Join(dir, "bin", "company-claude"),
	})

	fx := newProfileRegisterFixture(t, []RuntimeProfile{
		{ID: "prof-link", WorkspaceID: "ws-1", DisplayName: "Linked Claude", ProtocolFamily: "claude", CommandName: "claude", Enabled: true},
		{ID: "prof-other-link", WorkspaceID: "ws-1", DisplayName: "Other Claude", ProtocolFamily: "claude", CommandName: "company-claude", Enabled: true},
		{ID: "prof-no-pin", WorkspaceID: "ws-1", DisplayName: "Unpinned Codex", ProtocolFamily: "codex", CommandName: "claude", Enabled: true},
	}, http.StatusOK)
	d := fx.daemon
	d.cfg.Agents = map[string]AgentEntry{"claude": {Path: pinned}}
	d.cfg.AllowedProviders = map[string]bool{"claude": true, "codex": true}
	d.recordProfileLaunch("prof-other-link", pinned, "9.9.9", nil)

	if _, _, _, err := d.registerRuntimesForWorkspaceLocked(context.Background(), "ws-1"); err != nil {
		t.Fatalf("registerRuntimesForWorkspace: %v", err)
	}

	for _, path := range probed {
		if path != pinned {
			t.Errorf("probed %q; only the pinned executable %q may run", path, pinned)
		}
	}
	d.mu.Lock()
	linked := d.profileLaunchSpecs["prof-link"].path
	_, otherRecorded := d.profileLaunchSpecs["prof-other-link"]
	_, noPinRecorded := d.profileLaunchSpecs["prof-no-pin"]
	d.mu.Unlock()
	if linked != pinned {
		t.Fatalf("prof-link launch path = %q, want the pinned executable %q", linked, pinned)
	}
	if otherRecorded || noPinRecorded {
		t.Fatalf("rejected profiles kept launch specs: other=%v no-pin=%v", otherRecorded, noPinRecorded)
	}
	failed := map[string]string{}
	for _, f := range fx.sentFailures {
		id, _ := f["profile_id"].(string)
		reason, _ := f["reason"].(string)
		failed[id] = reason
	}
	for _, id := range []string{"prof-other-link", "prof-no-pin"} {
		if !strings.Contains(failed[id], "executable does not match the allowed provider") {
			t.Errorf("failed_profiles[%s] = %q, want the executable mismatch reason", id, failed[id])
		}
	}
	if _, ok := failed["prof-link"]; ok {
		t.Errorf("symlink to the pinned executable was rejected: %q", failed["prof-link"])
	}
}
