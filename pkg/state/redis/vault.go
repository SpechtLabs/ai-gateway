package redis

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// keyVaultChanges is the stream of changes for the workers. It has no
// limit: a change that is dropped would be a sign-in that a restore loses.
// An entry is a few hundred bytes, and the workers empty it every second.
const keyVaultChanges = "aigw:mcp:changes"

var (
	_ state.Vault     = (*Store)(nil)
	_ state.VaultJobs = (*Store)(nil)
)

// keyVault is the hash with the entries of one person. The registrations
// of the gateway itself are under the empty user.
func keyVault(user string) string { return "aigw:mcp:vault:" + user }

func keyVaultLock(user, server string) string {
	return "aigw:lock:mcp:" + user + "\x00" + server
}

func vaultField(kind, server string) string { return kind + "\x00" + server }

// newKeepScript writes an entry if its version is the expected one, and
// adds the change to the stream.
//
// KEYS: vault, changes
// ARGV: field, expected version, entry without version (JSON)
func newKeepScript() *redis.Script {
	return redis.NewScript(`
local current = redis.call('HGET', KEYS[1], ARGV[1])
local version = 0
if current then version = cjson.decode(current).version or 0 end
if version ~= tonumber(ARGV[2]) then return 0 end
local entry = cjson.decode(ARGV[3])
entry.version = version + 1
local encoded = cjson.encode(entry)
redis.call('HSET', KEYS[1], ARGV[1], encoded)
redis.call('XADD', KEYS[2], '*', 'entry', encoded)
return 1`)
}

// newDropScript replaces an entry with the mark of its removal, which has
// a version above the one that was there, and adds it to the stream.
//
// KEYS: vault, changes
// ARGV: field, tombstone (JSON)
func newDropScript() *redis.Script {
	return redis.NewScript(`
local current = redis.call('HGET', KEYS[1], ARGV[1])
local entry = cjson.decode(ARGV[2])
entry.version = 1
if current then entry.version = (cjson.decode(current).version or 0) + 1 end
local encoded = cjson.encode(entry)
redis.call('HSET', KEYS[1], ARGV[1], encoded)
redis.call('XADD', KEYS[2], '*', 'entry', encoded)
return 1`)
}

// newRestoreVaultedScript puts an entry back unless Redis has the same or a
// newer one.
//
// KEYS: vault
// ARGV: field, version, entry (JSON)
func newRestoreVaultedScript() *redis.Script {
	return redis.NewScript(`
local current = redis.call('HGET', KEYS[1], ARGV[1])
if current and (cjson.decode(current).version or 0) >= tonumber(ARGV[2]) then return 0 end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[3])
return 1`)
}

// newReleaseScript gives a lock back, if the owner still has it.
//
// KEYS: lock
// ARGV: owner
func newReleaseScript() *redis.Script {
	return redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0`)
}

// Vaulted implements state.Vault.
func (store *Store) Vaulted(ctx context.Context, kind, user, server string) (state.Vaulted, bool, humane.Error) {
	encoded, readErr := store.client.HGet(ctx, keyVault(user), vaultField(kind, server)).Bytes()
	if errors.Is(readErr, redis.Nil) {
		return state.Vaulted{}, false, nil
	}

	if readErr != nil {
		return state.Vaulted{}, false, humane.Wrap(readErr, "A sign-in at an MCP server could not be read.", advice)
	}

	var kept state.Vaulted
	if decodeErr := json.Unmarshal(encoded, &kept); decodeErr != nil {
		return state.Vaulted{}, false, humane.Wrap(decodeErr, "A sign-in at an MCP server can't be read as it is stored.", adviceBug)
	}

	if kept.Deleted {
		return state.Vaulted{Version: kept.Version}, false, nil
	}

	return kept, true, nil
}

// VaultedOf implements state.Vault.
func (store *Store) VaultedOf(ctx context.Context, user string) ([]state.Vaulted, humane.Error) {
	fields, readErr := store.client.HGetAll(ctx, keyVault(user)).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The sign-ins at MCP servers could not be read.", advice)
	}

	found := make([]state.Vaulted, 0, len(fields))

	for _, encoded := range fields {
		var kept state.Vaulted

		// An entry nobody can read is left out. The next change repairs it.
		if decodeErr := json.Unmarshal([]byte(encoded), &kept); decodeErr == nil && kept.Kind == state.KindGrant && !kept.Deleted {
			found = append(found, kept)
		}
	}

	return found, nil
}

// Vault implements state.Vault.
func (store *Store) Vault(ctx context.Context, kept state.Vaulted, expected int64) (bool, humane.Error) {
	kept.Version, kept.Deleted = 0, false

	encoded, encodeErr := json.Marshal(kept)
	if encodeErr != nil {
		return false, humane.Wrap(encodeErr, "A sign-in at an MCP server could not be written.", adviceBug)
	}

	written, keepErr := store.keep.Run(ctx, store.client, []string{keyVault(kept.User), keyVaultChanges},
		vaultField(kept.Kind, kept.Server), expected, encoded).Int()
	if keepErr != nil {
		return false, humane.Wrap(keepErr, "A sign-in at an MCP server could not be stored.", advice)
	}

	return written == 1, nil
}

// Drop implements state.Vault.
func (store *Store) Drop(ctx context.Context, kind, user, server string, now time.Time) humane.Error {
	// The values always encode.
	tombstone, _ := json.Marshal(state.Vaulted{Kind: kind, User: user, Server: server, UpdatedAt: now, Deleted: true})

	if dropErr := store.drop.Run(ctx, store.client, []string{keyVault(user), keyVaultChanges}, vaultField(kind, server), tombstone).Err(); dropErr != nil {
		return humane.Wrap(dropErr, "A sign-in at an MCP server could not be removed.", advice)
	}

	return nil
}

// Hold implements state.Vault.
func (store *Store) Hold(ctx context.Context, user, server, owner string, lease time.Duration) (bool, humane.Error) {
	held, lockErr := store.lock.Run(ctx, store.client, []string{keyVaultLock(user, server)}, owner, lease.Milliseconds()).Int()
	if lockErr != nil {
		return false, humane.Wrap(lockErr, "The right to refresh a sign-in could not be taken.", advice)
	}

	return held == 1, nil
}

// Release implements state.Vault.
func (store *Store) Release(ctx context.Context, user, server, owner string) humane.Error {
	if releaseErr := store.release.Run(ctx, store.client, []string{keyVaultLock(user, server)}, owner).Err(); releaseErr != nil {
		return humane.Wrap(releaseErr, "The right to refresh a sign-in could not be given back.", advice)
	}

	return nil
}

// WaitingVaulted implements state.VaultJobs.
func (store *Store) WaitingVaulted(ctx context.Context, count int64) ([]state.WaitingVaulted, humane.Error) {
	messages, readErr := store.client.XRangeN(ctx, keyVaultChanges, "-", "+", count).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The changed sign-ins could not be read.", advice)
	}

	waiting := make([]state.WaitingVaulted, 0, len(messages))

	for _, message := range messages {
		change := state.WaitingVaulted{ID: message.ID}

		// An entry nobody can read is returned empty, so that it is
		// forgotten instead of read again forever.
		text, _ := message.Values["entry"].(string)
		_ = json.Unmarshal([]byte(text), &change.Vaulted)

		waiting = append(waiting, change)
	}

	return waiting, nil
}

// ForgetVaulted implements state.VaultJobs.
func (store *Store) ForgetVaulted(ctx context.Context, identifiers []string) humane.Error {
	if len(identifiers) == 0 {
		return nil
	}

	if deleteErr := store.client.XDel(ctx, keyVaultChanges, identifiers...).Err(); deleteErr != nil {
		return humane.Wrap(deleteErr, "The stored sign-ins could not be removed from Redis.", advice)
	}

	return nil
}

// RestoreVaulted implements state.VaultJobs.
func (store *Store) RestoreVaulted(ctx context.Context, entries []state.Vaulted) humane.Error {
	for _, kept := range entries {
		encoded, encodeErr := json.Marshal(kept)
		if encodeErr != nil {
			return humane.Wrap(encodeErr, "A sign-in at an MCP server could not be written.", adviceBug)
		}

		restoreErr := store.restoreVaulted.Run(ctx, store.client, []string{keyVault(kept.User)}, vaultField(kept.Kind, kept.Server), kept.Version, encoded).Err()
		if restoreErr != nil {
			return humane.Wrap(restoreErr, "A sign-in at an MCP server could not be restored.", advice)
		}
	}

	return nil
}
