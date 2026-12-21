package redis

import (
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Redis runs each script as one step that nothing can interrupt. The scripts
// build the names of most keys themselves and touch keys of users, replicas
// and upstreams together, which is why Redis must not run in cluster mode.
//
// Every script gets one JSON document as ARGV[1].

// library holds the functions several scripts share.
const library = `
local arg = cjson.decode(ARGV[1])
local now = arg.now

local function int(value) return string.format('%.0f', value) end
local function num(value) return tonumber(value or '0') or 0 end

-- Writes a value as JSON. cjson writes a number with 14 digits, which turns
-- an amount from 10^14 on into a rounded number with an exponent that
-- nothing reads as an integer. Here a whole number keeps all its digits. A
-- table with a first element is a list, any other one an object.
local function encode(value)
  local kind = type(value)
  if kind == 'number' then
    if value == math.floor(value) and math.abs(value) < 2^63 then return int(value) end
    return string.format('%.17g', value)
  end
  if kind ~= 'table' then return cjson.encode(value) end
  local parts = {}
  if #value > 0 then
    for i, item in ipairs(value) do parts[i] = encode(item) end
    return '[' .. table.concat(parts, ',') .. ']'
  end
  for name, item in pairs(value) do parts[#parts + 1] = cjson.encode(tostring(name)) .. ':' .. encode(item) end
  return '{' .. table.concat(parts, ',') .. '}'
end
local function model_key(kind, c) return 'aigw:' .. kind .. ':' .. c.upstream .. ':' .. c.modelId end
local function breaker(c) return model_key('open', c) end

-- The windows of a user's budgets. A session window that isn't open yet has
-- no start, and opens only if asked to.
local function window(user, b, open)
  if b.duration == 0 then return b.start, b['end'] end
  local key = 'aigw:window:' .. b.name .. ':' .. user
  local start = redis.call('GET', key)
  -- The key ends with the window it was opened for. After the configuration
  -- made windows shorter, a longer one may still be there although it is over.
  if start and num(start) + b.duration > now then return num(start), num(start) + b.duration end
  if not open then return nil, 0 end
  redis.call('SET', key, int(now), 'EX', int(b.duration))
  return now, now + b.duration
end

local function spend_key(user, name, start) return 'aigw:spend:' .. name .. ':' .. int(start) .. ':' .. user end

local function budget_state(user, b)
  local start, stop = window(user, b, false)
  local spent, granted = 0, 0
  if start then
    local key = spend_key(user, b.name, start)
    spent = num(redis.call('GET', key))
    granted = num(redis.call('GET', key .. ':granted'))
  end
  return {name = b.name, spent = spent, granted = granted, limit = b.limit + granted, unlimited = b.unlimited, ['end'] = stop}
end

-- Opens the windows and returns what has to be charged at the end.
local function charges_of(user, budgets)
  local charges = {}
  for i, b in ipairs(budgets or {}) do
    local start, stop = window(user, b, true)
    charges[i] = {budget = b.name, start = start, ['end'] = stop}
  end
  return charges
end

-- A pool covers the last 60 seconds in steps of 5.
local STEP, SPAN = 5, 60
local function pool_used(key)
  local used, oldest = 0, nil
  local flat = redis.call('HGETALL', key)
  for i = 1, #flat, 2 do
    local at = num(flat[i])
    if at <= now - SPAN then redis.call('HDEL', key, flat[i])
    else
      used = used + num(flat[i + 1])
      if num(flat[i + 1]) > 0 and (not oldest or at < oldest) then oldest = at end
    end
  end
  return math.max(0, used), oldest
end
local function pool_add(key, at, tokens)
  redis.call('HINCRBY', key, int(at), int(tokens))
  redis.call('EXPIRE', key, SPAN * 2)
end
-- After a surprising 429 the limit drops, and grows back over ten minutes.
local function pool_limit(c)
  local lowered = redis.call('HMGET', model_key('lowered', c), 'share', 'at')
  if not lowered[1] then return c.pool.limit end
  return math.floor(c.pool.limit * math.min(1, num(lowered[1]) + (now - num(lowered[2])) / 600))
end

local function room(c, running, estimate)
  local used, oldest = pool_used(model_key('pool', c))
  local limit = pool_limit(c)
  local until_share = running and c.pool.runningUntil or c.pool.newUntil
  local flag = model_key('full', c)
  -- New sessions come back only once the pool is well below the mark.
  if not running and redis.call('EXISTS', flag) == 1 then until_share = until_share - 0.1 end
  if used == 0 or used + estimate <= limit * until_share then
    if not running then redis.call('DEL', flag) end
    return true
  end
  if not running then redis.call('SET', flag, 1, 'EX', SPAN * 2) end
  return false, oldest and (oldest + SPAN - now) or STEP,
    {code = 'quota_full', used = used, limit = limit, percent = math.floor(until_share * 100 + 0.5)}
end

-- Picks the upstream: the session's own first, then in order. Upstreams that
-- are out after errors come last, because trying one beats refusing.
local function choose(tried)
  local skipped, why, wait, last = {}, {}, nil, nil
  local session = arg.session ~= '' and ('aigw:session:' .. arg.session) or nil
  local field = 'upstream:' .. arg.model
  local home = session and redis.call('HGET', session, field) or nil
  if not home then home = nil end
  -- The session record decides, unless none of the encrypted content in the
  -- request comes from there.
  local sticky = home
  if arg.origins then
    local known = false
    for _, name in ipairs(arg.origins) do if name == home then known = true end end
    if not known then sticky = arg.origins[1] end
  end
  -- What was there in the last turn comes from the provider's cache.
  local last_input = num(session and redis.call('HGET', session, 'input:' .. arg.model))
  local function estimate(c)
    if c.upstream == home and not c.pool.countsCache then return c.pool.output + math.max(0, arg.inputTokens - last_input) end
    return c.pool.output + arg.inputTokens
  end
  local order = {}
  for i, c in ipairs(arg.candidates) do if c.upstream == sticky then order[#order + 1] = i end end
  local running = #order > 0
  for i, c in ipairs(arg.candidates) do if c.upstream ~= sticky then order[#order + 1] = i end end
  local chosen
  for _, i in ipairs(order) do
    local c = arg.candidates[i]
    if tried[c.upstream] then
      skipped[c.upstream] = 'it failed for this request'
      why[c.upstream] = {code = 'failed_before'}
    else
      local free, seconds, full = true, nil, nil
      if c.pool then free, seconds, full = room(c, running and c.upstream == sticky, estimate(c)) end
      if not free then
        skipped[c.upstream] = 'its quota is used up'
        why[c.upstream] = full
        wait = math.min(wait or seconds, seconds)
      elseif redis.call('EXISTS', breaker(c)) == 1 then
        skipped[c.upstream] = 'it is out after errors'
        why[c.upstream] = {code = 'breaker_open', since = num(redis.call('HGET', model_key('broke', c), 'openedAt'))}
        local left = redis.call('TTL', breaker(c))
        if not last or left < last.left then last = {index = i, left = left} end
      else chosen = i; break end
    end
  end
  -- What the answer says about the choice, for the trace of the request.
  local told = {skipped = skipped, home = home, reads = sticky ~= home and sticky or nil}
  if next(why) then told.why = why end
  if not chosen and last then chosen = last.index; told.lastResort = true end
  if not chosen then return nil, told, wait end
  local c = arg.candidates[chosen]
  local reserved
  if c.pool then
    local at = math.floor(now / STEP) * STEP
    local tokens = estimate(c)
    pool_add(model_key('pool', c), at, tokens)
    reserved = {key = model_key('pool', c), at = at, tokens = tokens}
  end
  if session then
    -- A single failure moves one request. The session moves only when its
    -- upstream is out or full.
    -- A record of another version with an unknown upstream stays as it is.
    local known = false
    for _, other in ipairs(arg.candidates) do if other.upstream == home then known = true end end
    local moved = known and home ~= c.upstream and not tried[home]
    if home and tried[home] then
      for _, other in ipairs(arg.candidates) do
        if other.upstream == home and redis.call('EXISTS', breaker(other)) == 1 then moved = true end
      end
    end
    if not home or moved then redis.call('HSET', session, field, c.upstream) end
    redis.call('HSET', session, 'input:' .. arg.model, int(arg.inputTokens))
    redis.call('EXPIRE', session, 86400)
  end
  return chosen, told, wait, reserved
end

local function give_back(reserved, used)
  if not reserved then return end
  if reserved.at > now - SPAN then pool_add(reserved.key, reserved.at, used - reserved.tokens)
  elseif used > reserved.tokens then pool_add(reserved.key, math.floor(now / STEP) * STEP, used - reserved.tokens) end
end

-- Takes a request out of those in flight, with the slot it holds, and returns
-- what was held for it.
local function take_out(replica, id, user)
  local inflight = 'aigw:inflight:' .. replica
  local raw = redis.call('HGET', inflight, id)
  if not raw then return nil end
  redis.call('HDEL', inflight, id)
  if redis.call('DECR', 'aigw:concurrent:' .. user) <= 0 then redis.call('DEL', 'aigw:concurrent:' .. user) end
  return cjson.decode(string.sub(raw, 1, string.find(raw, '\n', 1, true) - 1))
end

-- Lua writes an empty table as {}, which is not a list.
local function answer(value)
  if value.budgets and #value.budgets == 0 then value.budgets = nil end
  return encode(value)
end
`

// newStartScript records a request as in flight. ARGV[2] is the event.
//
// The client sends a script again when a connection broke before the answer
// came, and nobody knows whether it ran. So a start that finds its own
// request first takes back what it holds: counted twice, a slot would be
// lost for good, because one settle gives back one.
func newStartScript() *redis.Script {
	return redis.NewScript(library + `
if redis.call('EXISTS', 'aigw:ready') == 0 then return answer({verdict = 'rebuilding'}) end
local before = take_out(arg.replica, arg.id, arg.user)
if before then give_back(before.reserved, 0) end
if redis.call('EXISTS', 'aigw:lease:' .. arg.replica) == 0 then return answer({verdict = 'no_lease'}) end
local blocked = redis.call('HGET', 'aigw:blocked', arg.user)
if blocked then return answer({verdict = 'blocked', reason = blocked}) end

local states = {}
for i, b in ipairs(arg.budgets or {}) do
  states[i] = budget_state(arg.user, b)
  if not b.unlimited and states[i].spent >= states[i].limit then
    return answer({verdict = 'budget', exhausted = i - 1, budgets = states})
  end
end

local concurrent = 'aigw:concurrent:' .. arg.user
if num(redis.call('GET', concurrent)) >= arg.maxConcurrent then return answer({verdict = 'busy', budgets = states}) end

local chosen, told, wait, reserved = choose({})
told.budgets = states
if not chosen then told.verdict, told.retryAfter = wait and 'full' or 'none', wait; return answer(told) end

local held = encode({charges = charges_of(arg.user, arg.budgets), reserved = reserved, estimate = arg.estimate, chosen = arg.candidates[chosen]})
redis.call('HSET', 'aigw:inflight:' .. arg.replica, arg.id, held .. '\n' .. ARGV[2])
redis.call('INCR', concurrent)
redis.call('SADD', 'aigw:replicas', arg.replica)
told.verdict, told.candidate = 'ok', chosen - 1
return answer(told)`)
}

// newTakeBackScript takes back a start whose request never ran.
func newTakeBackScript() *redis.Script {
	return redis.NewScript(library + `
local held = take_out(arg.replica, arg.id, arg.user)
if not held then return 0 end
give_back(held.reserved, 0)
return 1`)
}

// newNextScript moves a running request to another upstream.
func newNextScript() *redis.Script {
	return redis.NewScript(library + `
local tried = {}
for _, name in ipairs(arg.tried) do tried[name] = true end
local inflight = 'aigw:inflight:' .. arg.replica
local raw = redis.call('HGET', inflight, arg.id)
local held, event
if raw then
  local split = string.find(raw, '\n', 1, true)
  held, event = cjson.decode(string.sub(raw, 1, split - 1)), string.sub(raw, split + 1)
  give_back(held.reserved, 0)
  held.reserved = nil
end
local chosen, told, wait, reserved = choose(tried)
if held then
  held.reserved = reserved
  if chosen then held.chosen = arg.candidates[chosen] end
  redis.call('HSET', inflight, arg.id, encode(held) .. '\n' .. event)
end
if not chosen then told.verdict, told.retryAfter = wait and 'full' or 'none', wait; return answer(told) end
told.verdict, told.candidate = 'ok', chosen - 1
return answer(told)`)
}

// newFailScript counts an error of a model at an upstream.
func newFailScript() *redis.Script {
	return redis.NewScript(library + `
if arg.lowerQuota then
  local key = model_key('lowered', arg)
  local old = redis.call('HMGET', key, 'share', 'at')
  local share = old[1] and math.min(1, num(old[1]) + (now - num(old[2])) / 600) or 1
  redis.call('HSET', key, 'share', tostring(math.max(0.1, share * 0.8)), 'at', int(now))
  redis.call('EXPIRE', key, 600)
end
if arg.openAfter == 0 then return 0 end
local key = model_key('failures', arg)
local count = redis.call('HINCRBY', key, arg.kind, 1)
redis.call('EXPIRE', key, 600)
if count < arg.openAfter then return 0 end
redis.call('DEL', key)
redis.call('SET', breaker(arg), arg.kind, 'EX', int(arg.openFor))
-- A break lasts until a request is answered there again, which the settle
-- script notes. Until then, being taken out again is the same break going
-- on, with the same start.
local broke = model_key('broke', arg)
local opened = redis.call('HGET', broke, 'openedAt') or int(now)
local failures = redis.call('HINCRBY', broke, 'failures', count)
redis.call('HSET', broke, 'openedAt', opened)
redis.call('EXPIRE', broke, 604800)
-- The history, for a worker to store. It is capped, so that it can't grow
-- without a worker. A replica of an older version sends less.
redis.call('XADD', 'aigw:breaks', 'MAXLEN', '~', '10000', '*', 'upstream', arg.upstream, 'modelId', arg.modelId,
  'model', arg.model or '', 'kind', arg.kind, 'failures', int(failures), 'openedAt', opened, 'until', int(now + arg.openFor),
  'status', int(arg.status or 0), 'message', arg.message or '', 'requestId', arg.requestId or '')
return 1`)
}

const (
	// settledFor is how long the gateway remembers a request it charged
	// with a measured cost. A replica that never got the answer to its
	// settle repeats it once it reaches Redis again, and a repeat that
	// comes after this time is charged a second time. An hour is far more
	// than a network partition that a replica survives, and costs about
	// 39 MB of Redis at 100 requests per second.
	settledFor = time.Hour

	// estimatedFor is how long it remembers a request that a worker
	// charged by estimate, for the replica that may still report the real
	// cost. A day is longer than any request.
	estimatedFor = 24 * time.Hour

	// lateFor is how long it remembers a request that could not be settled
	// at its end. The log has it as well, and charging it from there must
	// change nothing for as long as pkg/worker imports a log entry. Only
	// the requests that ended while Redis was away get such a key.
	lateFor = state.ImportWithin + time.Hour
)

// newSettleScript charges a request. ARGV[2] is the event. The `settled` key
// remembers what was charged, so that a repeat only adds the difference.
//
// It is the one key the gateway writes for every request, so it holds no
// more than the next settle reads, for no longer than one can come:
//
//   - After a measured cost it is that number, for settledFor. Then only two
//     things can follow. A replica whose settle ran but whose answer got lost
//     sends the same one again, as soon as it reaches Redis; the number shows
//     that nothing is to add. Or a worker that took the replica for dead
//     sends its estimate, within seconds, which the key's existence refuses.
//   - After a settle that came late, the same number stays for lateFor,
//     because somebody may still import it from the log.
//   - After a worker's estimate the replica may still be alive and report
//     the real cost when its request ends, however long that takes. The
//     difference then belongs to the windows the estimate was charged to, so
//     these are kept with the number, for estimatedFor. Only requests of
//     replicas that died get such a key.
func newSettleScript() *redis.Script {
	return redis.NewScript(library + `
-- Restoring overwrites the spend, so nothing may be added before it is done.
if redis.call('EXISTS', 'aigw:ready') == 0 then return redis.error_reply('REBUILDING the state is not restored yet') end
local settled = 'aigw:settled:' .. arg.id
local held = take_out(arg.replica, arg.id, arg.user)

-- The cost that was charged, and after an estimate a line with its charges.
local known, known_charges = redis.call('GET', settled), nil
local before = known
if known then
  local cut = string.find(known, '\n', 1, true)
  if cut then before, known_charges = string.sub(known, 1, cut - 1), string.sub(known, cut + 1) end
end
if before and arg.kind == 'estimated' then return 0 end

if held and held.reserved then
  give_back(held.reserved, arg.kind == 'estimated' and held.reserved.tokens or arg.quotaTokens)
end
if arg.healthy then
  redis.call('DEL', model_key('failures', arg))
  -- The first answer after a break is what ends it. An answer to a request
  -- that began before the model was taken out doesn't.
  local broke = model_key('broke', arg)
  local opened = redis.call('HGET', broke, 'openedAt')
  if opened and arg.startedAt >= num(opened) and redis.call('EXISTS', breaker(arg)) == 0 then
    redis.call('DEL', broke)
    redis.call('XADD', 'aigw:breaks', 'MAXLEN', '~', '10000', '*', 'upstream', arg.upstream, 'modelId', arg.modelId,
      'openedAt', opened, 'closedAt', int(now))
  end
end

local charges
if held then charges = held.charges
else
  charges = known_charges and cjson.decode(known_charges) or charges_of(arg.user, arg.budgets)
end

local difference = arg.cost - num(before)
local encoded = #charges > 0 and encode(charges) or '[]'
if arg.kind == 'estimated' then
  redis.call('SET', settled, int(arg.cost) .. '\n' .. encoded, 'EX', ` + strconv.Itoa(int(estimatedFor.Seconds())) + `)
else
  redis.call('SET', settled, int(arg.cost), 'EX', arg.late and ` + strconv.Itoa(int(lateFor.Seconds())) + ` or ` + strconv.Itoa(int(settledFor.Seconds())) + `)
end
-- The real event replaces an estimated one, even at the same cost.
if before and difference == 0 and not known_charges then return 0 end

for _, charge in ipairs(charges) do
  local key = spend_key(arg.user, charge.budget, charge.start)
  redis.call('INCRBY', key, int(difference))
  redis.call('EXPIREAT', key, int(charge['end'] + 86400))
end
redis.call('HINCRBY', 'aigw:totals', arg.day, int(difference))
redis.call('XADD', 'aigw:events', '*', 'id', arg.id, 'difference', int(difference), 'charges', encoded, 'event', ARGV[2])
return 1`)
}

// newBudgetsScript reads budgets without opening windows.
func newBudgetsScript() *redis.Script {
	return redis.NewScript(library + `
local states = {}
for i, b in ipairs(arg.budgets) do states[i] = budget_state(arg.user, b) end
return #states > 0 and encode(states) or '[]'`)
}

// newGrantScript raises a budget's limit in the current window. Like every
// script it may be sent twice, and then the second one only reads: money that
// is granted once must not count twice.
func newGrantScript() *redis.Script {
	return redis.NewScript(library + `
-- A grant would open a session window next to the one a worker is about to restore.
if redis.call('EXISTS', 'aigw:ready') == 0 then return redis.error_reply('REBUILDING the state is not restored yet') end
local start, stop = window(arg.user, arg.budgets[1], true)
if not redis.call('SET', 'aigw:granted:' .. arg.id, 1, 'NX', 'EX', 600) then return int(stop) end
local key = spend_key(arg.user, arg.budgets[1].name, start) .. ':granted'
if redis.call('INCRBY', key, int(arg.amount)) < 0 then redis.call('SET', key, 0) end
redis.call('EXPIREAT', key, int(stop + 86400))
return int(stop)`)
}

// newHealthScript reads the state of models at upstreams.
func newHealthScript() *redis.Script {
	return redis.NewScript(library + `
local states = {}
for i, c in ipairs(arg.candidates) do
  local left = redis.call('TTL', breaker(c))
  states[i] = {skippedUntil = left > 0 and now + left or 0, used = 0, limit = 0}
  if c.pool then
    states[i].used = pool_used(model_key('pool', c))
    states[i].limit = pool_limit(c)
  end
end
return #states > 0 and encode(states) or '[]'`)
}

// newForgetScript removes a replica once it has neither a lease nor requests.
//
// KEYS: lease, inflight, replicas
// ARGV: replica
func newForgetScript() *redis.Script {
	return redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then return 0 end
if redis.call('HLEN', KEYS[2]) > 0 then return 0 end
return redis.call('SREM', KEYS[3], ARGV[1])`)
}

// newLockScript takes or renews a lock.
//
// KEYS: lock
// ARGV: owner, milliseconds
func newLockScript() *redis.Script {
	return redis.NewScript(`
local owner = redis.call('GET', KEYS[1])
if owner and owner ~= ARGV[1] then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1`)
}
