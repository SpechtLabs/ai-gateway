package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/adminapi"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

// toolsInterval is how often the dashboard asks the MCP servers whether
// their tools changed. People keep what was approved either way, so this
// only decides how soon an administrator sees a change.
const toolsInterval = 15 * time.Minute

// pinnedServers are the keys of the servers whose tools have to be
// approved.
func pinnedServers(settings *config.Config) []string {
	var pinned []string

	for _, key := range slices.Sorted(maps.Keys(settings.MCP.Servers)) {
		if settings.MCP.Servers[key].PinsTools() {
			pinned = append(pinned, key)
		}
	}

	return pinned
}

// toolsDocument is the approved tools of the MCP servers. The dashboard
// publishes the same content right after an approval. The worker repeats
// it, so that it comes back by itself after Redis lost it.
func toolsDocument(tools store.Tools, pinned []string) worker.Document {
	return worker.Document{
		Name: state.DocumentTools,
		Read: func(ctx context.Context) ([]byte, humane.Error) {
			return catalog.Content(ctx, tools, pinned)
		},
		Check: func(content []byte) humane.Error {
			_, parseErr := catalog.Parse(content)

			return parseErr
		},
	}
}

// toolReview builds the review of the tools of MCP servers, or nothing
// where no server has pinned tools.
func (connections *connections) toolReview(settings *config.Config, personal *signIns, shelf catalog.Shelf, tools store.Tools) (*catalog.Reviewer, humane.Error) {
	pinned := pinnedServers(settings)
	if len(pinned) == 0 {
		return nil, nil //nolint:nilnil // no pinned server is a valid configuration, not a failure
	}

	clients, clientsErr := connections.upstreams(settings, personal, nil, nil)
	if clientsErr != nil {
		return nil, clientsErr
	}

	sources := make(map[string]catalog.Source, len(pinned))
	for _, key := range pinned {
		auth := settings.MCP.Servers[key].Auth
		sources[key] = catalog.Source{Server: clients[key], Personal: auth == config.MCPAuthUser, Named: auth == config.MCPAuthSigned, Attended: auth == config.MCPAuthExchange}
	}

	return catalog.NewReviewer(tools, shelf, sources), nil
}

// watchTools publishes what is approved and keeps looking at the servers
// while the dashboard runs.
func (pieces *adminPieces) watchTools(ctx context.Context) {
	reviewer := pieces.review
	if reviewer == nil {
		return
	}

	pieces.options = append(pieces.options, adminapi.WithToolReview(reviewer))

	// A server that doesn't answer is written into its review. Only a
	// database or a Redis that fails ends up in the log.
	go lifecycle.Loop(ctx, "look at the tools of MCP servers", toolsInterval, pieces.logger, func(ctx context.Context) humane.Error {
		// First what is approved, which a replica waits for. Asking the
		// servers can take as long as their timeouts.
		if publishErr := reviewer.Publish(ctx); publishErr != nil {
			return humane.Wrap(publishErr, "The approved tools of the MCP servers could not be published.", "Check that the dashboard reaches Postgres and Redis. Until it does, replicas keep the list they have.")
		}

		return reviewer.CheckAll(ctx)
	})
}

// stopsDocument is what administrators switched off about MCP. The
// dashboard publishes a switch the moment it is pulled. The worker repeats
// what the database says, so that it comes back after Redis lost it, and
// so that a stop that ended by itself leaves the document.
func stopsDocument(stored stop.Stored, clock func() time.Time) worker.Document {
	return worker.Document{
		Name: state.DocumentStops,
		Read: func(ctx context.Context) ([]byte, humane.Error) {
			return stop.Content(ctx, stored, clock())
		},
		Check: func(content []byte) humane.Error {
			_, parseErr := stop.Parse(content)

			return parseErr
		},
	}
}

// toolControl builds the switches of MCP for the dashboard, or nothing
// without a server.
func (connections *connections) toolControl(ctx context.Context, settings *config.Config, personal *signIns, shelf stop.Shelf, stored stop.Stored, signals *signals) []adminapi.Option {
	if len(settings.MCP.Servers) == 0 {
		return nil
	}

	servers := make([]stop.Server, 0, len(settings.MCP.Servers))
	for _, key := range slices.Sorted(maps.Keys(settings.MCP.Servers)) {
		server := settings.MCP.Servers[key]
		servers = append(servers, stop.Server{Key: key, Title: cmp.Or(server.Title, key), Personal: server.Auth == config.MCPAuthUser})
	}

	// A nil keeper in the interface would not be nil.
	var tokens stop.Tokens
	if personal.keeper != nil {
		tokens = personal.keeper
	}

	lever := stop.NewSwitch(stored, shelf, time.Now)

	// After a start the replicas get what the database says, without
	// waiting for a worker.
	if publishErr := lever.Publish(ctx); publishErr != nil {
		signals.Logger.Ctx(ctx).Warn("the MCP switches could not be published at the start, a worker does it within a minute", zap.Error(publishErr))
	}

	return []adminapi.Option{adminapi.WithToolControl(stop.NewControl(lever, tokens, servers))}
}
