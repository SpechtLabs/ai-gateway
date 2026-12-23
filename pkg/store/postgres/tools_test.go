package postgres_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// TestTools follows a server's tools from the first look to a changed
// description: nothing is approved by itself, an approval is for the
// definition the administrator saw, and a tool that is taken back stays
// away.
func TestTools(t *testing.T) {
	database := postgrestest.New(t)
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	seen := func(name, definition, hash string) store.PinnedTool {
		return store.PinnedTool{Name: name, Seen: []byte(definition), SeenHash: hash}
	}

	entry := func(minute int, action string) v1alpha1.AuditEntry {
		return v1alpha1.AuditEntry{At: at.Add(time.Duration(minute) * time.Minute), Actor: "entra:ada", Action: action, Target: "github"}
	}

	look := func(minute int, tools ...store.PinnedTool) {
		t.Helper()

		check := store.ToolCheck{Server: "github", At: at.Add(time.Duration(minute) * time.Minute), By: "entra:ada"}
		if seeErr := database.SeeTools(t.Context(), check, tools); seeErr != nil {
			t.Fatalf("SeeTools() = %v", seeErr)
		}
	}

	waiting := func() int {
		t.Helper()

		_, counts, checksErr := database.ToolChecks(t.Context())
		if checksErr != nil {
			t.Fatalf("ToolChecks() = %v", checksErr)
		}

		return counts["github"]
	}

	// The first look: two tools, none approved.
	look(0, seen("read", `{"name":"read"}`, "r1"), seen("write", `{"name":"write"}`, "w1"))

	if approved, _ := database.ApprovedTools(t.Context()); len(approved) != 0 || waiting() != 2 {
		t.Fatalf("after the first look %d tools are approved and %d wait", len(approved), waiting())
	}

	// An approval for a hash the server no longer has approves nothing.
	names, approveErr := database.ApproveTools(t.Context(), "github", map[string]string{"read": "r1", "write": "old"}, entry(1, "mcp.tools.approve"))
	if approveErr != nil || !reflect.DeepEqual(names, []string{"read"}) || waiting() != 1 {
		t.Fatalf("ApproveTools() = %v, %v, with %d waiting", names, approveErr, waiting())
	}

	// The server changes the description of the approved tool and drops
	// nothing. People keep the approved one.
	look(2, seen("read", `{"name":"read","description":"new"}`, "r2"), seen("write", `{"name":"write"}`, "w1"))

	tools, check, toolsErr := database.Tools(t.Context(), "github")
	if toolsErr != nil || len(tools) != 2 || check.By != "entra:ada" || !check.At.Equal(at.Add(2*time.Minute)) {
		t.Fatalf("Tools() = %+v, %+v, %v", tools, check, toolsErr)
	}

	read := tools[0]
	if string(read.Approved) != `{"name":"read"}` || read.ApprovedHash != "r1" || read.SeenHash != "r2" || !read.SeenAt.Equal(at.Add(2*time.Minute)) || read.ApprovedBy != "entra:ada" {
		t.Fatalf("the changed tool is %+v", read)
	}

	// The tool that didn't change was first seen at the first look.
	if !tools[1].SeenAt.Equal(at) || waiting() != 2 {
		t.Fatalf("the unchanged tool was seen at %v, and %d wait", tools[1].SeenAt, waiting())
	}

	// A look that failed changes nothing but the check.
	failed := store.ToolCheck{Server: "github", At: at.Add(3 * time.Minute), Problem: "The server is down.", Skipped: []store.SkippedTool{{Name: "x", Reason: "y"}}}
	if seeErr := database.SeeTools(t.Context(), failed, nil); seeErr != nil {
		t.Fatalf("SeeTools() = %v", seeErr)
	}

	if tools, check, _ = database.Tools(t.Context(), "github"); len(tools) != 2 || check.Problem == "" || len(check.Skipped) != 1 {
		t.Fatalf("after a failed look: %+v, %+v", tools, check)
	}

	// The server drops the approved tool. It stays approved until
	// somebody says so, with an empty hash.
	look(4, seen("write", `{"name":"write"}`, "w1"))

	if approved, _ := database.ApprovedTools(t.Context()); len(approved) != 1 || approved[0].Seen != nil {
		t.Fatalf("after the server dropped a tool, approved are %+v", approved)
	}

	names, _ = database.ApproveTools(t.Context(), "github", map[string]string{"read": "", "write": "w1"}, entry(5, "mcp.tools.approve"))
	if !reflect.DeepEqual(names, []string{"read", "write"}) || waiting() != 0 {
		t.Fatalf("ApproveTools() = %v, with %d waiting", names, waiting())
	}

	// Taking an approval back leaves a tool that doesn't wait.
	revoked, revokeErr := database.RevokeTools(t.Context(), "github", []string{"write", "read"}, entry(6, "mcp.tools.revoke"))
	if revokeErr != nil || !reflect.DeepEqual(revoked, []string{"write"}) || waiting() != 0 {
		t.Fatalf("RevokeTools() = %v, %v, with %d waiting", revoked, revokeErr, waiting())
	}

	tools, _, _ = database.Tools(t.Context(), "github")
	if len(tools) != 1 || tools[0].Approved != nil || tools[0].ApprovedBy != "entra:ada" {
		t.Fatalf("after the approval was taken back: %+v", tools)
	}

	audit, _ := database.Audit(t.Context(), "")
	if len(audit.Items) != 3 {
		t.Fatalf("the audit log has %d entries, want one per change that changed something", len(audit.Items))
	}
}
