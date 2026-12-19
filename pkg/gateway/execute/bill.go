package execute

import (
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// reasoningAllowance is the output assumed for reasoning that never showed
// up in a stream, when the client left before the provider reported it.
const reasoningAllowance = 1000

// bill adds up the calls of one request. Each is priced by itself, because
// prices depend on the size of a single call.
type bill struct {
	usage   cost.Usage
	total   cost.Micros
	partial bool
}

func (bill *bill) add(price cost.Price, usage cost.Usage) {
	bill.total += price.Of(usage)

	bill.usage.Input += usage.Input
	bill.usage.Output += usage.Output
	bill.usage.CacheRead += usage.CacheRead
	bill.usage.CacheWrite += usage.CacheWrite
	bill.usage.CacheWrite1h += usage.CacheWrite1h
	bill.usage.WebSearches += usage.WebSearches
}

// fill writes the sum into the event.
func (bill *bill) fill(event *state.Event) {
	event.Usage, event.Cost = bill.usage, bill.total
	if bill.partial {
		event.Kind = state.KindPartial
	}
}

// charge adds one answer to the bill.
func (run *run) charge(candidate decide.Candidate, meter protocol.Meter, bodyBytes int, clientGone bool) {
	usage, complete := meter.Usage()

	if !complete {
		run.bill.partial = run.bill.partial || run.job.billable()

		// Without a word about the input, all of it counts as new.
		if !meter.Reported() {
			usage.Input = cost.TokensOf(int64(bodyBytes))
		}

		if clientGone || !meter.Reported() {
			usage.Output += reasoningAllowance
		}
	}

	run.quotaTokens += candidate.Target.Quota.Tokens(usage)

	if run.job.billable() {
		run.bill.add(candidate.Target.Price, usage)
	}
}
