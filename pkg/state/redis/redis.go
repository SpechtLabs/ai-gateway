// Package redis keeps the shared state in Redis or Valkey.
//
//	redis.go    the connection and the request path
//	scripts.go  what has to happen in one step
//	replica.go  leases, snapshots and published documents
//	jobs.go     what workers do: orphans, events, locks, restoring
//	admin.go    budgets, grants, blocks and web sessions
package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// commandTimeout bounds one read or write, and everything a request or
	// a replica's lease waits for. Without the second part, a Redis that
	// swallows packets would hold a request for one timeout per open
	// connection and several more for new ones.
	commandTimeout = 2 * time.Second

	// TokenUser is the user a token of the platform signs in as. Memorystore
	// knows no other:
	// https://github.com/valkey-io/valkey-go/blob/main/valkeygcp/README.md
	TokenUser = "default"

	// TokenMaxAge is the MaxAge for a password that is a token of the
	// platform. Such a token is valid for an hour, so every connection has
	// signed in with one that was valid in the last half hour, whatever the
	// server does with a connection whose token has expired.
	TokenMaxAge = 30 * time.Minute

	advice = "Check that Redis is running and that `state.redis` points to it."

	adviceBug = "Report this as a bug."
)

// The keys that are used here. The scripts know more of them.
const (
	keyReady     = "aigw:ready"
	keyReplicas  = "aigw:replicas"
	keyProofs    = "aigw:proofs"
	keyEvents    = "aigw:events"
	keyBreaks    = "aigw:breaks"
	keyRefusals  = "aigw:refusals"
	keyBlocked   = "aigw:blocked"
	keyTotals    = "aigw:totals"
	keyDocuments = "aigw:documents"
	keyVersions  = "aigw:versions"
)

func keyLease(replica string) string    { return "aigw:lease:" + replica }
func keyInflight(replica string) string { return "aigw:inflight:" + replica }

// Settings are the connection settings.
type Settings struct {
	// Address is host:port.
	Address string

	// Username is optional.
	Username string

	// Password returns the secret. It is asked for every new connection,
	// because tokens expire. Nil means no password.
	Password func(ctx context.Context) (string, humane.Error)

	// TLS turns on encryption. The server's certificate is always checked.
	TLS bool

	// CA returns the certificate authorities that may have signed the
	// server's certificate, as PEM. It is asked again for new connections.
	// Nil means the authorities of the system.
	CA func(ctx context.Context) (string, humane.Error)

	// ServerName is the name or address the certificate has to be for.
	// Empty means the host of Address.
	ServerName string

	// MaxAge is how old a connection gets before another replaces it. A
	// password that is a token needs it: a connection signs in once, so
	// only a new one shows Redis a current token. Zero means no limit.
	MaxAge time.Duration
}

// Store keeps the state in Redis.
type Store struct {
	client *redis.Client
	clock  func() time.Time

	start, takeBack, next, fail, settle, budgets, grant, health, forget, lock *redis.Script

	keep, drop, restoreVaulted, release, forgetValue *redis.Script
}

var (
	_ state.Store    = (*Store)(nil)
	_ state.Replica  = (*Store)(nil)
	_ state.Jobs     = (*Store)(nil)
	_ state.Counts   = (*Store)(nil)
	_ state.Admin    = (*Store)(nil)
	_ state.Counters = (*Store)(nil)
)

// Option configures a Store.
type Option func(*Store)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(store *Store) { store.clock = clock }
}

// New returns a store. It connects on first use.
func New(settings Settings, options ...Option) *Store {
	connection := &redis.Options{
		Addr:                  settings.Address,
		ReadTimeout:           commandTimeout,
		WriteTimeout:          commandTimeout,
		ContextTimeoutEnabled: true,
		ConnMaxLifetime:       settings.MaxAge,
	}

	if settings.Password != nil {
		connection.CredentialsProviderContext = func(ctx context.Context) (string, string, error) {
			password, passwordErr := settings.Password(ctx)
			if passwordErr != nil {
				return "", "", humane.Wrap(passwordErr, "There is no password for Redis.", "Check `state.redis.password`.")
			}

			return settings.Username, password, nil
		}
	}

	store := &Store{
		clock: time.Now,
		start: newStartScript(), takeBack: newTakeBackScript(), next: newNextScript(), fail: newFailScript(), settle: newSettleScript(),
		budgets: newBudgetsScript(), grant: newGrantScript(), health: newHealthScript(), forget: newForgetScript(), lock: newLockScript(),
		keep: newKeepScript(), drop: newDropScript(), restoreVaulted: newRestoreVaultedScript(), release: newReleaseScript(), forgetValue: newForgetValueScript(),
	}

	for _, option := range options {
		option(store)
	}

	if settings.TLS {
		connection.Dialer = newDialer(settings, store.clock).dial
	}

	store.client = redis.NewClient(connection)

	return store
}

// Close closes the connections.
func (store *Store) Close() humane.Error {
	if closeErr := store.client.Close(); closeErr != nil {
		return humane.Wrap(closeErr, "The connections to Redis could not be closed.", "This is harmless at shutdown.")
	}

	return nil
}

// Ping reports whether Redis answers.
func (store *Store) Ping(ctx context.Context) humane.Error {
	if pingErr := store.client.Ping(ctx).Err(); pingErr != nil {
		return humane.Wrap(pingErr, "Redis doesn't answer.", advice)
	}

	return nil
}

// startArguments are what the scripts see of a start.
type startArguments struct {
	state.Start

	Now   int64    `json:"now"`
	ID    string   `json:"id"`
	User  string   `json:"user"`
	Model string   `json:"model"`
	Tried []string `json:"tried,omitempty"`
}

func (store *Store) startArguments(start state.Start, tried []string) startArguments {
	return startArguments{Start: start, Now: store.clock().Unix(), ID: start.Event.RequestID, User: start.Event.User, Model: start.Event.Model, Tried: tried}
}

// Start implements state.Store.
func (store *Store) Start(ctx context.Context, start state.Start) (state.Started, humane.Error) {
	return store.pick(ctx, store.start, store.startArguments(start, nil), start.Event)
}

// TakeBack implements state.Store.
func (store *Store) TakeBack(ctx context.Context, start state.Start) humane.Error {
	if runErr := store.run(ctx, store.takeBack, nil, store.startArguments(start, nil)); runErr != nil {
		return humane.Wrap(runErr, "Redis could not take back the request.", advice)
	}

	return nil
}

// Next implements state.Store.
func (store *Store) Next(ctx context.Context, start state.Start, tried []string) (state.Started, humane.Error) {
	return store.pick(ctx, store.next, store.startArguments(start, tried), start.Event)
}

func (store *Store) pick(ctx context.Context, script *redis.Script, arguments startArguments, event state.Event) (state.Started, humane.Error) {
	encodedEvent, encodeErr := json.Marshal(event)
	if encodeErr != nil {
		return state.Started{}, humane.Wrap(encodeErr, "The request could not be recorded.", adviceBug)
	}

	var started state.Started
	if runErr := store.run(ctx, script, &started, arguments, encodedEvent); runErr != nil {
		return state.Started{}, humane.Wrap(runErr, "Redis could not start the request.", advice)
	}

	return started, nil
}

// bounded limits a command with everything it takes: waiting for a
// connection, opening one, and trying again.
func bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, commandTimeout)
}

// run runs a script with its arguments as JSON, and decodes its answer.
func (store *Store) run(ctx context.Context, script *redis.Script, answer, arguments any, more ...any) humane.Error {
	encoded, encodeErr := json.Marshal(arguments)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The arguments could not be encoded.", adviceBug)
	}

	ctx, cancel := bounded(ctx)
	defer cancel()

	result, runErr := script.Run(ctx, store.client, nil, append([]any{encoded}, more...)...).Result()
	if runErr != nil {
		return humane.Wrap(runErr, "Redis refused a script.", advice)
	}

	if answer == nil {
		return nil
	}

	if decodeErr := json.Unmarshal([]byte(fmt.Sprint(result)), answer); decodeErr != nil {
		return humane.Wrap(decodeErr, "The answer of a script can't be read.", adviceBug)
	}

	return nil
}

// Fail implements state.Store.
func (store *Store) Fail(ctx context.Context, failure state.Failure) humane.Error {
	failErr := store.run(ctx, store.fail, nil, map[string]any{
		argNow: store.clock().Unix(), "upstream": failure.Upstream, "modelId": failure.ModelID, "kind": failure.Kind,
		"openAfter": failure.OpenAfter, "openFor": int64(failure.OpenFor.Seconds()), "lowerQuota": failure.LowerQuota,
		"model": failure.Model, "status": failure.Status, "message": failure.Message, "requestId": failure.RequestID,
	})
	if failErr != nil {
		return humane.Wrap(failErr, "An error of an upstream could not be counted.", advice)
	}

	return nil
}

type settleArguments struct {
	Now         int64          `json:"now"`
	ID          string         `json:"id"`
	User        string         `json:"user"`
	Replica     string         `json:"replica"`
	Upstream    string         `json:"upstream"`
	ModelID     string         `json:"modelId"`
	Day         string         `json:"day"`
	Cost        cost.Micros    `json:"cost"`
	Kind        state.Kind     `json:"kind"`
	QuotaTokens int64          `json:"quotaTokens"`
	Healthy     bool           `json:"healthy"`
	Late        bool           `json:"late,omitempty"`
	StartedAt   int64          `json:"startedAt"`
	Budgets     []state.Budget `json:"budgets,omitempty"`
}

// Settle implements state.Store.
func (store *Store) Settle(ctx context.Context, settlement state.Settlement) humane.Error {
	event := settlement.Event

	encoded, encodeErr := json.Marshal(event)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The usage event could not be encoded.", adviceBug)
	}

	settleErr := store.run(ctx, store.settle, nil, settleArguments{
		Now: store.clock().Unix(), ID: event.RequestID, User: event.User, Replica: settlement.Replica, Upstream: event.Upstream, ModelID: event.ModelID,
		Day: event.StartedAt.UTC().Format(time.DateOnly), Cost: event.Cost, Kind: event.Kind,
		QuotaTokens: settlement.QuotaTokens, Healthy: settlement.Healthy, Budgets: settlement.Budgets,
		Late: settlement.Late, StartedAt: event.StartedAt.Unix(),
	}, encoded)
	if settleErr != nil {
		return humane.Wrap(settleErr, "Redis could not settle the request.", advice)
	}

	return nil
}

// sessionLife is how long a conversation is remembered after its last turn.
const sessionLife = 24 * time.Hour

// SessionModel implements state.Store.
func (store *Store) SessionModel(ctx context.Context, session, name, proposed string) (string, humane.Error) {
	if session == "" {
		return proposed, nil
	}

	ctx, cancel := bounded(ctx)
	defer cancel()

	var chosen *redis.StringCmd

	key, field := "aigw:session:"+session, "model:"+name

	_, pipeErr := store.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HSetNX(ctx, key, field, proposed)
		pipe.Expire(ctx, key, sessionLife)
		chosen = pipe.HGet(ctx, key, field)

		return nil
	})
	if pipeErr != nil {
		return "", humane.Wrap(pipeErr, "The model of the session could not be read.", advice)
	}

	return chosen.Val(), nil
}
