package bindingtx

import (
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Violations already present in the fork, including call sites added by
// upstream merges, pinned per file and message. Any new violation still
// fails, and a count must be lowered when a call site moves onto
// bindingtx.Begin or db.NewBinding.
var prefixGuardBaseline = map[string]int{
	"cmd/server/main.go: standalone queries must use db.NewBinding":                                         1,
	"cmd/server/notification_listeners.go: standalone queries must use db.NewBinding":                       1,
	"cmd/server/notification_question.go: standalone queries must use db.NewBinding":                        2,
	"cmd/server/notification_question.go: use bindingtx.Begin before any row lock":                          1,
	"internal/connectedapps/lark.go: use bindingtx.Begin before any row lock":                               1,
	"internal/handler/account_deletion.go: use bindingtx.Begin before any row lock":                         1,
	"internal/handler/account_deletion_cleanup.go: use bindingtx.Begin before any row lock":                 3,
	"internal/handler/account_suspension.go: use bindingtx.Begin before any row lock":                       1,
	"internal/handler/agent_env_batch.go: use bindingtx.Begin before any row lock":                          1,
	"internal/handler/chat.go: use bindingtx.Begin before any row lock":                                     3,
	"internal/handler/comment_delivery_obligation.go: standalone queries must use db.NewBinding":            1,
	"internal/handler/daemon.go: use bindingtx.Begin before any row lock":                                   1,
	"internal/handler/doc.go: use bindingtx.Begin before any row lock":                                      2,
	"internal/handler/doc_comment.go: use bindingtx.Begin before any row lock":                              3,
	"internal/handler/github_local_pr.go: use bindingtx.Begin before any row lock":                          2,
	"internal/handler/inbox_snooze.go: use bindingtx.Begin before any row lock":                             3,
	"internal/handler/issue_status.go: use bindingtx.Begin before any row lock":                             1,
	"internal/handler/issue_tree.go: use bindingtx.Begin before any row lock":                               1,
	"internal/handler/project.go: use bindingtx.Begin before any row lock":                                  1,
	"internal/handler/project_workbench.go: use bindingtx.Begin before any row lock":                        2,
	"internal/handler/read_batch.go: standalone queries must use db.NewBinding":                             2,
	"internal/handler/runtime_local_skills.go: use bindingtx.Begin before any row lock":                     1,
	"internal/handler/sidebar_projects.go: use bindingtx.Begin before any row lock":                         1,
	"internal/handler/squad.go: use bindingtx.Begin before any row lock":                                    2,
	"internal/handler/storage_cleanup.go: use bindingtx.Begin before any row lock":                          2,
	"internal/handler/task_supplement.go: use bindingtx.Begin before any row lock":                          1,
	"internal/handler/testdata/comment_delivery_restart/main.go: standalone queries must use db.NewBinding": 1,
	"internal/handler/two_factor.go: use bindingtx.Begin before any row lock":                               5,
	"internal/handler/two_factor_passkey.go: use bindingtx.Begin before any row lock":                       2,
	"internal/handler/verification_code_send.go: use bindingtx.Begin before any row lock":                   1,
	"internal/handler/workspace.go: use bindingtx.Begin before any row lock":                                1,
	"internal/mcpoauth/service.go: use bindingtx.Begin before any row lock":                                 2,
	"internal/secretrekey/secretrekey.go: use bindingtx.Begin before any row lock":                          1,
	"internal/service/autopilot.go: use bindingtx.Begin before any row lock":                                1,
	"internal/service/autopilot_chat_turn.go: use bindingtx.Begin before any row lock":                      1,
	"internal/service/instruction_change.go: use bindingtx.Begin before any row lock":                       1,
	"internal/service/issue_waiting_summary.go: standalone queries must use db.NewBinding":                  1,
	"internal/service/issue_waiting_summary.go: use bindingtx.Begin before any row lock":                    1,
	"internal/service/issue_wakeup.go: use bindingtx.Begin before any row lock":                             1,
	"internal/service/project_checkin.go: use bindingtx.Begin before any row lock":                          1,
	"internal/service/request_reports.go: standalone queries must use db.NewBinding":                        1,
	"internal/service/request_reports.go: use bindingtx.Begin before any row lock":                          2,
	"internal/service/storage_quota_notice.go: use bindingtx.Begin before any row lock":                     1,
	"internal/service/task.go: use bindingtx.Begin before any row lock":                                     1,
}

var resourceGuardBaseline = map[string]int{
	"internal/handler/doc.go: pooled database access via internal/handler/Handler.resolveActor (h.requireDocVisibilityChange)":     2,
	"internal/handler/issue_workflow.go: pooled database access via internal/handler/Handler.taskRun (h.saveHandoffOnProjectCopy)": 1,
}

var guardPosition = regexp.MustCompile(`^([^:]+):\d+:\d+:`)

func guardBaselineKey(violation string) string {
	return guardPosition.ReplaceAllString(strings.ReplaceAll(violation, "../../../", ""), "$1:")
}

func checkGuardBaseline(t *testing.T, violations []string, baseline map[string]int) {
	t.Helper()
	found := map[string][]string{}
	for _, v := range violations {
		key := guardBaselineKey(v)
		found[key] = append(found[key], v)
	}
	keys := make([]string, 0, len(found)+len(baseline))
	for key := range found {
		keys = append(keys, key)
	}
	for key := range baseline {
		if _, ok := found[key]; !ok {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		switch got, want := len(found[key]), baseline[key]; {
		case got > want:
			t.Errorf("%d new violation(s), pinned %d:\n%s", got-want, want, strings.Join(found[key], "\n"))
		case got < want:
			t.Errorf("%s: %d pinned, %d remain; lower the baseline", key, want, got)
		}
	}
}
