package grace

import (
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// memory is what a replica saw of budgets. It is guarded by the store.
type memory struct {
	// budgets holds the last state by user and budget.
	budgets map[string]map[string]state.BudgetState

	// alone is what unknown users spent since Redis went away.
	alone map[string]cost.Micros

	// running counts requests by user, and owners maps them to users.
	running map[string]int64
	owners  map[string]string
}

func newMemory() *memory {
	return &memory{budgets: map[string]map[string]state.BudgetState{}, alone: map[string]cost.Micros{}, running: map[string]int64{}, owners: map[string]string{}}
}

func (memory *memory) see(user string, budgets []state.BudgetState) {
	delete(memory.alone, user)

	if len(budgets) == 0 {
		return
	}

	if memory.budgets[user] == nil {
		memory.budgets[user] = map[string]state.BudgetState{}
	}

	for _, budget := range budgets {
		memory.budgets[user][budget.Name] = budget
	}
}

// check returns the budgets as far as they are known, and the index of one
// without room, or -1.
func (memory *memory) check(user string, budgets []state.Budget, allowance cost.Micros, now int64) ([]state.BudgetState, int) {
	states := make([]state.BudgetState, 0, len(budgets))

	for index, budget := range budgets {
		known, seen := memory.budgets[user][budget.Name]

		switch {
		case !seen:
			known = state.BudgetState{Name: budget.Name, Spent: memory.alone[user], Limit: min(budget.Limit, allowance), Unlimited: budget.Unlimited, End: budget.End}
		case known.End != 0 && known.End <= now:
			// The new window is remembered, so that what is spent in it
			// counts for the next request.
			known.Spent, known.Granted, known.End = 0, 0, budget.End
			known.Limit = budget.Limit
			memory.budgets[user][budget.Name] = known
		}

		states = append(states, known)

		if !known.Unlimited && known.Spent >= known.Limit {
			return states, index
		}
	}

	return states, -1
}

func (memory *memory) begin(request, user string) {
	if _, exists := memory.owners[request]; !exists {
		memory.owners[request] = user
		memory.running[user]++
	}
}

// finish adds the cost to what is remembered, so that budgets hold while
// Redis is away.
func (memory *memory) finish(settlement state.Settlement) {
	user := settlement.Event.User

	if _, exists := memory.owners[settlement.Event.RequestID]; exists {
		delete(memory.owners, settlement.Event.RequestID)

		if memory.running[user]--; memory.running[user] <= 0 {
			delete(memory.running, user)
		}
	}

	memory.alone[user] += settlement.Event.Cost

	for _, budget := range settlement.Budgets {
		if known, seen := memory.budgets[user][budget.Name]; seen {
			known.Spent += settlement.Event.Cost
			memory.budgets[user][budget.Name] = known
		}
	}
}
