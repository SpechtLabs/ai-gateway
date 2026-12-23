package mocks

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Tools is a store.Tools that keeps everything in memory.
type Tools struct {
	// Problem fails every method, if set.
	Problem humane.Error

	mutex   sync.Mutex
	tools   map[string]store.PinnedTool
	checks  map[string]store.ToolCheck
	entries []v1alpha1.AuditEntry
}

var _ store.Tools = (*Tools)(nil)

func toolKey(server, name string) string { return server + "\x00" + name }

// begin locks the mock. The caller unlocks it.
func (kept *Tools) begin() humane.Error {
	kept.mutex.Lock()

	if kept.tools == nil {
		kept.tools, kept.checks = map[string]store.PinnedTool{}, map[string]store.ToolCheck{}
	}

	return kept.Problem
}

// Recorded returns the entries of the audit log.
func (kept *Tools) Recorded() []v1alpha1.AuditEntry {
	kept.mutex.Lock()
	defer kept.mutex.Unlock()

	return slices.Clone(kept.entries)
}

// SeeTools implements store.Tools.
func (kept *Tools) SeeTools(_ context.Context, check store.ToolCheck, seen []store.PinnedTool) humane.Error {
	problem := kept.begin()
	defer kept.mutex.Unlock()

	if problem != nil {
		return problem
	}

	kept.checks[check.Server] = check
	if check.Problem != "" {
		return nil
	}

	listed := map[string]bool{}

	for _, tool := range seen {
		listed[tool.Name] = true

		stored := kept.tools[toolKey(check.Server, tool.Name)]
		if stored.SeenHash != tool.SeenHash {
			stored.SeenAt = check.At
		}

		stored.Server, stored.Name, stored.Seen, stored.SeenHash, stored.Cleaned = check.Server, tool.Name, tool.Seen, tool.SeenHash, tool.Cleaned
		kept.tools[toolKey(check.Server, tool.Name)] = stored
	}

	for key, stored := range kept.tools {
		if stored.Server != check.Server || listed[stored.Name] || stored.Seen == nil {
			continue
		}

		stored.Seen, stored.SeenHash, stored.SeenAt, stored.Cleaned = nil, "", check.At, 0
		kept.tools[key] = stored
	}

	kept.forget()

	return nil
}

// forget drops what is neither listed nor approved.
func (kept *Tools) forget() {
	maps.DeleteFunc(kept.tools, func(_ string, stored store.PinnedTool) bool { return stored.Seen == nil && stored.Approved == nil })
}

// sorted returns the tools that match, by server and name.
func (kept *Tools) sorted(matches func(store.PinnedTool) bool) []store.PinnedTool {
	found := []store.PinnedTool{}

	for _, stored := range kept.tools {
		if matches(stored) {
			found = append(found, stored)
		}
	}

	slices.SortFunc(found, func(left, right store.PinnedTool) int {
		return strings.Compare(toolKey(left.Server, left.Name), toolKey(right.Server, right.Name))
	})

	return found
}

// Tools implements store.Tools.
func (kept *Tools) Tools(_ context.Context, server string) ([]store.PinnedTool, store.ToolCheck, humane.Error) {
	problem := kept.begin()
	defer kept.mutex.Unlock()

	if problem != nil {
		return nil, store.ToolCheck{}, problem
	}

	return kept.sorted(func(stored store.PinnedTool) bool { return stored.Server == server }), kept.checks[server], nil
}

// ApprovedTools implements store.Tools.
func (kept *Tools) ApprovedTools(context.Context) ([]store.PinnedTool, humane.Error) {
	problem := kept.begin()
	defer kept.mutex.Unlock()

	if problem != nil {
		return nil, problem
	}

	return kept.sorted(func(stored store.PinnedTool) bool { return stored.Approved != nil }), nil
}

// ToolChecks implements store.Tools.
func (kept *Tools) ToolChecks(context.Context) ([]store.ToolCheck, map[string]int, humane.Error) {
	problem := kept.begin()
	defer kept.mutex.Unlock()

	if problem != nil {
		return nil, nil, problem
	}

	checks := make([]store.ToolCheck, 0, len(kept.checks))
	for _, server := range slices.Sorted(maps.Keys(kept.checks)) {
		checks = append(checks, kept.checks[server])
	}

	waiting := map[string]int{}

	for _, stored := range kept.tools {
		if stored.SeenHash != stored.ApprovedHash && (stored.Approved != nil || stored.ApprovedBy == "") {
			waiting[stored.Server]++
		}
	}

	return checks, waiting, nil
}

// ApproveTools implements store.Tools.
func (kept *Tools) ApproveTools(_ context.Context, server string, hashes map[string]string, entry v1alpha1.AuditEntry) ([]string, humane.Error) {
	problem := kept.begin()
	defer kept.mutex.Unlock()

	if problem != nil {
		return nil, problem
	}

	var approved []string

	for _, name := range slices.Sorted(maps.Keys(hashes)) {
		stored, known := kept.tools[toolKey(server, name)]
		if !known || stored.SeenHash != hashes[name] || stored.SeenHash == stored.ApprovedHash {
			continue
		}

		stored.Approved, stored.ApprovedHash, stored.ApprovedBy, stored.ApprovedAt = stored.Seen, stored.SeenHash, entry.Actor, entry.At
		kept.tools[toolKey(server, name)] = stored
		approved = append(approved, name)
	}

	if len(approved) > 0 {
		kept.forget()
		kept.entries = append(kept.entries, store.NamingTools(entry, approved))
	}

	return approved, nil
}

// RevokeTools implements store.Tools.
func (kept *Tools) RevokeTools(_ context.Context, server string, names []string, entry v1alpha1.AuditEntry) ([]string, humane.Error) {
	problem := kept.begin()
	defer kept.mutex.Unlock()

	if problem != nil {
		return nil, problem
	}

	var revoked []string

	for _, name := range slices.Sorted(slices.Values(names)) {
		stored, known := kept.tools[toolKey(server, name)]
		if !known || stored.Approved == nil {
			continue
		}

		stored.Approved, stored.ApprovedHash, stored.ApprovedBy, stored.ApprovedAt = nil, "", entry.Actor, entry.At
		kept.tools[toolKey(server, name)] = stored
		revoked = append(revoked, name)
	}

	if len(revoked) > 0 {
		kept.forget()
		kept.entries = append(kept.entries, store.NamingTools(entry, revoked))
	}

	return revoked, nil
}
