//go:build e2e

package e2e_test

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/tidwall/gjson"
)

// policies is the tree the worker of the local stack reads.
const policies = "../../../../deploy/local/policies"

// claude returns the calls the fake provider of the Claude models got whose
// body contained the marker. It is the provider without a name.
func claude(marker string) []gjson.Result {
	GinkgoHelper()

	calls := gjson.Parse(control(http.MethodGet, "/control/requests?contains="+url.QueryEscape(marker), "")).Array()

	return slices.DeleteFunc(calls, func(call gjson.Result) bool { return !call.Get("contains").Bool() })
}

// decided returns why a request of a user for a model went the way it did,
// once its event is there.
func decided(user, requested string) answer {
	GinkgoHelper()

	var id string

	Eventually(func() string {
		id = mine(user, "/usage/events").get(`items.#(requestedModel=="` + requested + `").requestId`)

		return id
	}).ShouldNot(BeEmpty())

	decision := mine(user, "/usage/events/"+id+"/decision")
	Expect(decision.status).To(Equal(http.StatusOK), decision.body)

	return decision
}

// Who may use what, where it runs and what it may cost are rules in
// deploy/local/policies. Each spec here names the rule it relies on.
var _ = Describe("the policies", func() {
	BeforeEach(func() {
		control(http.MethodPost, "/control/reset", "")
		DeferCleanup(func() { control(http.MethodPost, "/control/reset", "") })
	})

	It("give a model to the people a rule about access names, and say which rule", func() {
		// access/main.sigil: everybody but sales gets `general`, which
		// doesn't cover the restricted group `fable`. Engineering gets it,
		// and sales gets two groups instead of `general`.
		user := unique("access")

		refused := ask(token(user, ""), "/v1/messages", prompt("claude-fable-5-2", ""))
		Expect(refused.status).To(Equal(http.StatusForbidden), refused.body)
		Expect(refused.header.Get("X-Aigw-Error")).To(Equal("model_not_allowed"))
		Expect(refused.body).NotTo(ContainSubstring(".sigil"), "an error for a client names no rule")

		Expect(ask(token(user, "sales"), "/v1/messages", prompt("claude-opus-5-5", "")).status).To(Equal(http.StatusForbidden))
		Expect(ask(token(user, "sales"), "/v1/messages", prompt("claude-sonnet-5-5", "")).status).To(Equal(http.StatusOK))

		general := decided(user, "claude-sonnet-5-5")
		Expect(general.get("allowed.code")).To(Equal("grant_rule"), general.body)
		Expect(general.get("allowed.sentence")).To(And(ContainSubstring("access/main.sigil:"), ContainSubstring("sales_plan"), ContainSubstring(`"sonnet"`)))

		Eventually(func() int {
			return ask(token(user, "engineering"), "/v1/messages", prompt("claude-fable-5-2", "")).status
		}).Should(Equal(http.StatusOK))

		fable := decided(user, "claude-fable-5-2")
		Expect(fable.get("model")).To(Equal("claude-fable-5-2"), fable.body)
		Expect(fable.get("allowed.sentence")).To(And(ContainSubstring("engineering_builds_with_it"), ContainSubstring(`"fable"`)))
	})

	It("answer a name with the model a `serve` rule names, and bill it under both", func() {
		// models/main.sigil: "claude-opus-5" => serve(as: "claude-opus-5-5").
		// The name has no entry under `models`, so no list has it.
		user := unique("serve")
		bearer := token(user, "")

		answered := ask(bearer, "/v1/messages", `{"model":"claude-opus-5","max_tokens":10,"messages":[{"role":"user","content":"serve-prompt"}]}`)
		Expect(answered.status).To(Equal(http.StatusOK), answered.body)
		Expect(claude("serve-prompt")).To(HaveLen(1))
		Expect(claude("serve-prompt")[0].Get("model").String()).To(Equal("claude-opus-5-5"), "the provider gets the model, not the name")

		decision := decided(user, "claude-opus-5")
		Expect(decision.get("requestedModel")).To(Equal("claude-opus-5"))
		Expect(decision.get("model")).To(Equal("claude-opus-5-5"))
		Expect(decision.get("renamed.code")).To(Equal("alias"), decision.body)
		Expect(decision.get("renamed.sentence")).To(And(ContainSubstring("models/main.sigil:"), ContainSubstring("short_name")))

		Expect(mine(user, "/usage/events").get(`items.#(requestedModel=="claude-opus-5").model`)).To(Equal("claude-opus-5-5"))

		list := call(http.MethodGet, gatewayURL+"/v1/models?limit=1000", bearer, "", map[string]string{"anthropic-version": "2023-06-01"})
		Expect(gjson.Get(list.body, `data.#(id=="claude-opus-5")`).Exists()).To(BeFalse())

		// The access is the one of the model that answers.
		Expect(ask(token(user, "sales"), "/v1/messages", prompt("claude-opus-5", "")).status).To(Equal(http.StatusForbidden))
		Expect(ask(token(user, "sales"), "/v1/messages", prompt("haiku", "")).status).To(Equal(http.StatusOK))
	})

	It("send a request along the upstreams of a `route` rule, in its order", func() {
		// models/main.sigil: gpt-* runs at mock-bedrock, then mock-foundry.
		// Bedrock fails here, so the second step answers. Whether Bedrock
		// was called first depends on the specs before this one, which may
		// have taken it out, so the order is read from the decision.
		behave("bedrock", `{"status":503}`)

		user := unique("route")
		answered := ask(token(user, ""), "/v1/responses", `{"model":"gpt-6.1-sol","store":false,"input":"Which way?"}`)
		Expect(answered.status).To(Equal(http.StatusOK), answered.body)
		Expect(reached("foundry", "Which way?")).To(Equal(1))

		decision := decided(user, "gpt-6.1-sol")
		Expect(decision.get("candidates.#.upstream")).To(Equal(`["mock-bedrock","mock-foundry"]`), decision.body)
		Expect(decision.get("routed.code")).To(Equal("route_rule"), decision.body)
		Expect(decision.get("routed.sentence")).To(And(ContainSubstring("models/main.sigil:"), ContainSubstring("fill_bedrock_quota")))
		Expect(decision.get(`candidates.#(outcome=="called")#.upstream`)).To(Or(Equal(`["mock-foundry"]`), Equal(`["mock-bedrock","mock-foundry"]`)), decision.body)

		// decision-* has one step, and nothing else is ever tried.
		models := admin(http.MethodGet, "/models", "")
		Expect(models.status).To(Equal(http.StatusOK), models.body)
		Expect(models.get(`items.#(name=="gpt-6.1-sol").routeReason`)).To(Equal("fill_bedrock_quota"), models.body)
		Expect(models.get(`items.#(name=="gpt-6.1-sol").routeRule`)).To(HavePrefix("models/main.sigil:"))
		Expect(models.get(`items.#(name=="decision-1").routeReason`)).To(Equal("own_deployment"))
	})

	It("refuse a pair of formats that no rule about translation names", func() {
		// translation/main.sigil lets Anthropic's format reach every GPT
		// model but the small one.
		user := unique("pair")
		bearer := token(user, "")
		messages := func(model string) answer {
			return ask(bearer, "/v1/messages", `{"model":"`+model+`","max_tokens":10,"messages":[{"role":"user","content":"pair-prompt"}]}`)
		}

		refused := messages("gpt-6-luna")
		Expect(refused.status).To(Equal(http.StatusBadRequest), refused.body)
		Expect(refused.header.Get("X-Aigw-Error")).To(Equal("unsupported_by_model"))
		Expect(refused.get("error.type")).To(Equal("invalid_request_error"), "Anthropic's clients read the error in their own format")
		Expect(refused.body).NotTo(Or(ContainSubstring(".sigil"), ContainSubstring("mock")))
		Expect(reached("bedrock", "pair-prompt")+reached("foundry", "pair-prompt")).To(BeZero(), "a refused request reached a provider")

		var decision answer

		Eventually(func() int {
			decision = mine(user, "/usage/events/"+refused.header.Get("X-Aigw-Request-Id")+"/decision")

			return decision.status
		}).Should(Equal(http.StatusOK), "the record of the refusal never arrived")
		Expect(decision.get("candidates.#.reason.code")).To(Equal(`["translation_not_allowed","translation_not_allowed"]`), decision.body)
		Expect(decision.get("attempts.#")).To(Equal("0"))

		// The model's own format passes, and the large model takes the
		// format the small one doesn't get.
		own := ask(bearer, "/v1/responses", `{"model":"gpt-6-luna","store":false,"input":"pair-prompt"}`)
		Expect(own.status).To(Equal(http.StatusOK), own.body)
		Expect(messages("gpt-6.1-sol").status).To(Equal(http.StatusOK))
		Expect(reached("bedrock", "pair-prompt") + reached("foundry", "pair-prompt")).To(Equal(2))
	})

	It("limit a budget with a rule, below a row of the limits file and above the default", func() {
		// budget/main.sigil gives engineering $600 a week. The default of
		// `weekly` in aigw.yaml is $100, and limits.csv has a row for
		// mock:tiny, which wins over both.
		weekly := func(user, groups string) float64 {
			list := call(http.MethodGet, adminURL+"/api/v1/budgets/me", token(user, groups), "", nil)
			Expect(list.status).To(Equal(http.StatusOK), list.body)

			return gjson.Get(list.body, `items.#(name=="weekly").limitMicros`).Float() / 1e6
		}

		user := unique("budget")
		Expect(weekly(user, "")).To(BeEquivalentTo(100))
		Expect(weekly(user, "engineering")).To(BeEquivalentTo(600))

		small := weekly("tiny", "")
		Expect(small).To(BeNumerically("<", 100))
		Expect(weekly("tiny", "engineering")).To(Equal(small), "a row of the limits file comes before a rule")

		// The replicas count against the same limit: the header of an
		// answer says what is left of it.
		answered := ask(token(user, "engineering"), "/v1/messages", prompt("claude-sonnet-5-5", ""))
		Expect(answered.status).To(Equal(http.StatusOK), answered.body)
		Expect(answered.header.Values("X-Aigw-Budget")).To(ContainElement(ContainSubstring("weekly")))
	})

	// The worker reads the tree once a minute, and a replica looks for news
	// every few seconds. The spec changes files that the stack has mounted,
	// and takes them away again.
	It("keep the last tree while one kind of a new one is broken, and take it once it compiles", Serial, func(ctx SpecContext) {
		directory := filepath.Join(policies, "e2e")
		Expect(os.MkdirAll(directory, 0o755)).To(Succeed())
		DeferCleanup(func() { Expect(os.RemoveAll(directory)).To(Succeed()) })

		user := unique("reload")
		opus := func() int {
			return ask(token(user, "sales,e2e-reload"), "/v1/messages", prompt("claude-opus-5-5", "")).status
		}
		// Each replica takes a new tree at its own moment, so one answer
		// says nothing about the others. Twelve in a row reach all three.
		everywhere := func(status int) func() bool {
			return func() bool {
				for range 12 {
					if opus() != status {
						return false
					}
				}

				return true
			}
		}
		limit := func() float64 {
			list := call(http.MethodGet, adminURL+"/api/v1/budgets/me", token(user, "engineering"), "", nil)

			return gjson.Get(list.body, `items.#(name=="weekly").limitMicros`).Float() / 1e6
		}
		budget := func(dollars string) {
			Expect(os.WriteFile(filepath.Join(directory, "budget.sigil"), []byte("policy e2e.budget: GatewayBudget@1\n\n"+
				"when \"engineering\" in user.groups {\n  limit(reason: e2e_reload, budget: \"weekly\", dollars: "+dollars+")\n}\n"), 0o644)).To(Succeed())
		}

		Expect(opus()).To(Equal(http.StatusForbidden), "sales has no Opus before the new rule")
		Expect(limit()).To(BeEquivalentTo(600))

		// A new rule about access that compiles, and rules about budgets
		// that don't: the limit is not a number. The worker shares no
		// part of such a tree, so the rule about access doesn't arrive
		// either, for longer than the worker takes to read the tree.
		Expect(os.WriteFile(filepath.Join(directory, "access.sigil"), []byte("policy e2e.access: GatewayAccess@1\n\n"+
			"when \"e2e-reload\" in user.groups {\n  models(reason: e2e_reload, groups: [\"general\"])\n}\n"), 0o644)).To(Succeed())
		budget(`"a lot"`)

		Consistently(opus).WithContext(ctx).WithTimeout(80 * time.Second).WithPolling(2 * time.Second).Should(Equal(http.StatusForbidden))
		Expect(limit()).To(BeEquivalentTo(600))
		Expect(ask(token(user, "engineering"), "/v1/messages", prompt("claude-sonnet-5-5", "")).status).To(Equal(http.StatusOK))

		// Once every kind compiles, all of it arrives on every replica
		// and at the admin role.
		budget("700")

		Eventually(everywhere(http.StatusOK)).WithContext(ctx).WithTimeout(3 * time.Minute).WithPolling(time.Second).Should(BeTrue())
		Eventually(limit).WithContext(ctx).Should(BeEquivalentTo(700))

		// Without the files the tree is the one of the repository again.
		Expect(os.RemoveAll(directory)).To(Succeed())
		Eventually(everywhere(http.StatusForbidden)).WithContext(ctx).WithTimeout(3 * time.Minute).WithPolling(time.Second).Should(BeTrue())
		Eventually(limit).WithContext(ctx).Should(BeEquivalentTo(600))
	}, SpecTimeout(10*time.Minute))
})
