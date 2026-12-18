package daemon

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestAntigravityStartupCleanupRespectsBundleReadOnly(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		name := "ordinary"
		if readOnly {
			name = "read-only"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(key, root)
			}
			dir := filepath.Join(root, "multica-agy-mcp-fixture")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "mcp_config.json")
			if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			d := &Daemon{cfg: Config{BundleReadOnly: readOnly}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			d.cleanupAntigravityMcpDirs()
			if readOnly {
				if data, err := os.ReadFile(file); err != nil || string(data) != "{}" {
					t.Fatalf("restricted startup changed MCP state: %q, %v", data, err)
				}
			} else if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("ordinary startup did not clean its fixture: %v", err)
			}
		})
	}
}
