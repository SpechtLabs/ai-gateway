package execute

import (
	"strings"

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
	shares := meter.Shares()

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

	// A broken answer has no list of its calls to rely on, only the model
	// that began it.
	if !complete || len(shares) == 0 {
		shares = []protocol.Share{{Model: last(shares), Usage: usage}}
	}

	run.name(candidate, meter.Model())

	for _, share := range shares {
		run.quotaTokens += candidate.Target.Quota.Tokens(share.Usage)

		if run.job.billable() {
			run.bill.add(run.prices.of(share), share.Usage)
		}
	}
}

// name puts the model that really answered into the usage record. A
// provider that falls back by itself answers with one of the further models
// of the request, and a record that named the model that was asked would
// say that this one wrote an answer it declined. What the client sent stays
// in RequestedModel, and ModelID stays what the provider received.
func (run *run) name(candidate decide.Candidate, answered string) {
	if answered == "" {
		return
	}

	// The first price is the model that was asked. A model nobody named
	// can't be told from it by name.
	index := run.prices.find(answered)
	if index < 1 || index > len(run.job.Decision.Others) || index > len(candidate.Others) {
		return
	}

	run.event.Model = run.job.Decision.Others[index-1]
}

// find returns the place of the model a provider reported, by the longest
// of its names that fits, or -1.
func (prices prices) find(reported string) int {
	best, length := -1, 0

	for index, known := range prices {
		for _, name := range known.names {
			if name != "" && len(name) > length && isNamed(reported, name) {
				best, length = index, len(name)
			}
		}
	}

	return best
}

func last(shares []protocol.Share) string {
	if len(shares) == 0 {
		return ""
	}

	return shares[len(shares)-1].Model
}

// priced is a model the provider may run for a request, under every name
// it can go by.
type priced struct {
	names []string
	price cost.Price
}

// prices holds what the models of a request cost at one upstream, the model
// that was asked first.
type prices []priced

// newPrices lists the models of a request at the upstream of a candidate.
// The further ones reach the provider under the name the client wrote, so
// the provider can report that name, the configured one or its own. All
// three lists are in the order of the request.
func newPrices(job *Job, candidate decide.Candidate) prices {
	listed := make(prices, 0, 1+len(candidate.Others))
	listed = append(listed, priced{names: []string{candidate.Target.ModelID, job.Decision.Model, job.Request.Model}, price: candidate.Target.Price})

	for index, other := range candidate.Others {
		names := []string{other.ModelID}

		if index < len(job.Decision.Others) {
			names = append(names, job.Decision.Others[index])
		}

		if index < len(job.Request.OtherModels) {
			names = append(names, job.Request.OtherModels[index])
		}

		listed = append(listed, priced{names: names, price: other.Price})
	}

	return listed
}

// of returns the price of the model that ran. A model nobody named costs
// what the dearest one would, so that a surprise is never cheap.
func (prices prices) of(share protocol.Share) cost.Price {
	if share.Model == "" || len(prices) == 1 {
		return prices[0].price
	}

	if best := prices.find(share.Model); best >= 0 {
		return prices[best].price
	}

	dearest := prices[0].price

	for _, known := range prices[1:] {
		if known.price.Of(share.Usage) > dearest.Of(share.Usage) {
			dearest = known.price
		}
	}

	return dearest
}

// isNamed reports whether a provider means the model by what it reports. It
// can add the date of a snapshot, as in `claude-opus-4-8-20260115`. Anything
// else after the name is another model: `claude-opus-5-5` is not
// `claude-opus-5`.
func isNamed(reported, name string) bool {
	date, dated := strings.CutPrefix(reported, name+"-")
	if !dated {
		return reported == name
	}

	return len(date) == len("20060102") && strings.Trim(date, "0123456789") == ""
}
