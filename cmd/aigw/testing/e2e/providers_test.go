//go:build e2e

package e2e_test

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/tidwall/gjson"
)

// codex is a conversation as Codex keeps it: every item goes back with the
// next request.
type codex struct {
	bearer string
	items  []string
	turns  int
}

const shell = `{"type":"function","name":"shell","parameters":{"type":"object","properties":{"command":{"type":"string"}}}}`

// turn sends the conversation and keeps what comes back.
func (codex *codex) turn(text string) {
	GinkgoHelper()

	codex.turns++
	codex.items = append(codex.items, fmt.Sprintf(`{"type":"message","role":"user","content":[{"type":"input_text","text":%q}]}`, text))

	got := ask(codex.bearer, "/v1/responses", `{"model":"gpt-6.1-sol","store":false,"include":["reasoning.encrypted_content"],"reasoning":{"effort":"high"},"tools":[`+
		shell+`],"input":[`+strings.Join(codex.items, ",")+`]}`)
	Expect(got.status).To(Equal(http.StatusOK), got.body)

	for _, item := range gjson.Get(got.body, "output").Array() {
		codex.items = append(codex.items, item.Raw)

		if item.Get("type").String() == "function_call" {
			codex.items = append(codex.items, fmt.Sprintf(`{"type":"function_call_output","call_id":%q,"output":"result-%d"}`, item.Get("call_id").String(), codex.turns))
		}
	}
}

func (codex *codex) compact() {
	GinkgoHelper()

	got := ask(codex.bearer, "/v1/responses/compact", `{"model":"gpt-6.1-sol","input":[`+strings.Join(codex.items, ",")+`]}`)
	Expect(got.status).To(Equal(http.StatusOK), got.body)

	codex.items = nil
	for _, item := range gjson.Get(got.body, "output").Array() {
		codex.items = append(codex.items, item.Raw)
	}
}

var _ = Describe("providers", func() {
	BeforeEach(func() {
		control(http.MethodPost, "/control/reset", "")
		DeferCleanup(func() { control(http.MethodPost, "/control/reset", "") })
	})

	refusals := func(provider string) int {
		count := 0
		for _, call := range received(provider, "") {
			if status := call.Get("status").Int(); status >= 400 && status < 500 {
				count++
			}
		}

		return count
	}

	// bedrockIsBack waits until Bedrock answers again. A spec that ran just
	// before, in this run or in the last one, may have taken the model out,
	// which lasts two minutes, or used up the quota of the minute. Somebody
	// new asks each time, because a session stays where it was answered.
	bedrockIsBack := func() {
		GinkgoHelper()

		Eventually(func(g Gomega) {
			marker := unique("back")
			g.Expect(ask(token(marker, ""), "/v1/responses", `{"model":"gpt-6.1-sol","store":false,"input":"Is anybody there, `+marker+`?"}`).status).To(Equal(http.StatusOK))
			g.Expect(reached("bedrock", marker)).To(BeNumerically(">=", 1))
		}).WithTimeout(150 * time.Second).WithPolling(500 * time.Millisecond).Should(Succeed())

		control(http.MethodPost, "/control/reset", "")
	}

	DescribeTable("a Codex session survives the outage of either provider", func(first, second string) {
		bedrockIsBack()

		session := &codex{bearer: token(unique("codex"), "")}

		if first == "foundry" {
			behave("bedrock", `{"status":503}`)
		}

		session.turn(`Look around. [[tool:shell {"command":"ls"}]]`)
		session.turn("Think about it.")
		Expect(reached(first, "Think about it.")).To(BeNumerically(">=", 1))

		behave(first, `{"status":503}`)
		behave(second, `{}`)

		session.turn(`Go on. [[tool:shell {"command":"pwd"}]]`)
		session.turn("And again.")
		session.compact()
		session.turn("After the compaction.")
		Expect(reached(second, "After the compaction.")).To(Equal(1))

		// And back, with the compacted session.
		behave(second, `{"status":503}`)
		behave(first, `{}`)
		Eventually(func() int {
			return ask(session.bearer, "/v1/responses", `{"model":"gpt-6.1-sol","store":false,"input":[`+strings.Join(session.items, ",")+`,{"type":"message","role":"user","content":"Back home."}]}`).status
		}).Should(Equal(http.StatusOK))
		Expect(reached(first, "Back home.")).To(BeNumerically(">=", 1))

		Expect(refusals(first)+refusals(second)).To(BeZero(), "a provider refused content")
	},
		Entry("from Bedrock to Foundry", "bedrock", "foundry"),
		Entry("from Foundry to Bedrock", "foundry", "bedrock"),
	)

	It("fills the Bedrock quota first and sends the rest to Foundry", func() {
		bedrockIsBack()

		control(http.MethodPut, "/bedrock/control/quota", `{"tokensPerMinute":400000,"outputWeight":10,"defaultMaxOutput":4000}`)
		control(http.MethodPut, "/bedrock/control/behavior", `{"chunks":100,"chunkDelayMillis":1}`)

		var (
			group    sync.WaitGroup
			mutex    sync.Mutex
			statuses = map[int]int{}
		)

		bearers := make([]string, 50)
		for index := range bearers {
			bearers[index] = token(unique(fmt.Sprintf("quota%d", index)), "")
		}

		// Every request is a new session with 4,000 tokens of room to write.
		for index := range 600 {
			group.Go(func() {
				defer GinkgoRecover()

				got := ask(bearers[index%len(bearers)], "/v1/responses", fmt.Sprintf(`{"model":"gpt-6.1-sol","max_output_tokens":4000,"input":"question %d"}`, index))

				mutex.Lock()
				defer mutex.Unlock()

				statuses[got.status]++
			})
		}

		group.Wait()

		bedrock, foundry := len(received("bedrock", "")), len(received("foundry", ""))
		GinkgoWriter.Printf("bedrock %d, foundry %d, refused by bedrock %d, answers %v\n", bedrock, foundry, refusals("bedrock"), statuses)

		Expect(statuses).To(Equal(map[int]int{http.StatusOK: 600}))
		Expect(bedrock).To(BeNumerically(">", 30))
		Expect(foundry).To(BeNumerically(">", 30))
		Expect(refusals("bedrock")).To(BeZero())
	})

	It("says whose failure it was, and remembers when a model was taken out", func() {
		bedrockIsBack()

		marker := unique("health")
		began := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
		started := time.Now().UTC().Add(-time.Second).Format(time.RFC3339)

		behave("bedrock", `{"status":503}`)

		// Three server errors in a row take a model out. The spec before
		// this one may have used up the Bedrock quota of the minute. A
		// request that comes then goes to Foundry, and its session stays
		// there, so a person who asks again never reaches Bedrock. So
		// somebody new asks each time, until Bedrock has failed three of
		// these requests, and what follows looks at the requests of this
		// spec and at this model only.
		Eventually(func(g Gomega) {
			bearer := token(unique("health"), "")
			g.Expect(ask(bearer, "/v1/responses", `{"model":"gpt-6.1-sol","store":false,"input":"Is anybody there, `+marker+`?"}`).status).To(Equal(http.StatusOK))
			g.Expect(reached("bedrock", marker)).To(BeNumerically(">=", 3))
		}).WithTimeout(90 * time.Second).WithPolling(250 * time.Millisecond).Should(Succeed())

		// The event names both calls, and nobody's failure: Foundry answered.
		Eventually(func(g Gomega) {
			events := admin(http.MethodGet, "/usage/events?order=desc&from="+started+"&q="+url.QueryEscape(`"mock-bedrock" in tried && "mock-foundry" in tried && error_code == ""`), "")
			g.Expect(events.status).To(Equal(http.StatusOK), events.body)
			g.Expect(events.get("items.0.tried.0.upstream")).To(Equal("mock-bedrock"), events.body)
			g.Expect(events.get("items.0.tried.0.kind")).To(Equal("server_error"))
			g.Expect(events.get("items.0.tried.0.status")).To(Equal("503"))
			g.Expect(events.get("items.0.upstream")).To(Equal("mock-foundry"))
			g.Expect(events.get("items.0.side")).To(BeEmpty())
		}).Should(Succeed())

		// The report is read from totals the worker keeps, and the break
		// reaches Postgres through Redis.
		Eventually(func(g Gomega) {
			report := admin(http.MethodGet, "/health?from="+began, "")
			g.Expect(report.status).To(Equal(http.StatusOK), report.body)

			var moved, rescued, failed int64

			for _, failover := range gjson.Get(report.body, "failovers").Array() {
				if failover.Get("from").String() == "mock-bedrock" && failover.Get("to").String() == "mock-foundry" && failover.Get("kind").String() == "server_error" {
					moved += failover.Get("requests").Int()
				}
			}

			for _, bucket := range gjson.Get(report.body, `buckets.#(upstream=="mock-bedrock")#`).Array() {
				rescued += bucket.Get("rescued").Int()
				failed += bucket.Get("failed.provider").Int()
			}

			g.Expect(moved).To(BeNumerically(">=", 1), report.body)
			g.Expect(rescued).To(BeNumerically(">=", 1), report.body)
			g.Expect(failed).To(BeZero(), "requests that Foundry answered count as failed at Bedrock")

			taken := gjson.Get(report.body, `breaks.#(upstream=="mock-bedrock")#|#(model=="gpt-6.1-sol")`)
			g.Expect(taken.Get("kind").String()).To(Equal("server_error"), report.body)
			g.Expect(taken.Get("lastStatus").Int()).To(BeEquivalentTo(http.StatusServiceUnavailable))
			g.Expect(taken.Get("lastRequestId").String()).NotTo(BeEmpty())
			g.Expect(taken.Get("failures").Int()).To(BeNumerically(">=", 1))

			// The break lasts until a request is answered there again,
			// and Bedrock still fails.
			g.Expect(taken.Get("until").String()).NotTo(BeEmpty(), report.body)
			g.Expect(taken.Get("closedAt").Exists()).To(BeFalse(), report.body)
		}).Should(Succeed())

		Expect(mine(unique("nobody"), "/health").status).To(Equal(http.StatusForbidden))
	})

	It("counts what it refuses before a request starts, with a code for programs", func() {
		user := unique("refused")
		began := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)

		unknown := ask(token(user, ""), "/v1/messages", prompt("no-such-model", ""))
		Expect(unknown.status).To(Equal(http.StatusNotFound), unknown.body)
		Expect(unknown.header.Get("X-Aigw-Error")).To(Equal("unknown_model"))
		Expect(unknown.get("error.aigw_code")).To(Equal("unknown_model"), unknown.body)
		Expect(unknown.get("error.type")).To(Equal("not_found_error"), "Anthropic's clients read this field")

		stranger := ask("", "/v1/responses", `{"model":"gpt-6.1-sol","input":"Let me in."}`)
		Expect(stranger.status).To(Equal(http.StatusUnauthorized), stranger.body)
		Expect(stranger.header.Get("X-Aigw-Error")).To(Equal("sign_in_required"))
		Expect(stranger.get("error.aigw_code")).To(Equal("sign_in_required"), stranger.body)

		// The replicas send their counts every few seconds, and the worker
		// copies them to Postgres.
		Eventually(func(g Gomega) {
			report := admin(http.MethodGet, "/health?from="+began, "")
			g.Expect(report.status).To(Equal(http.StatusOK), report.body)

			g.Expect(gjson.Get(report.body, `refusals.#(code=="unknown_model").count`).Int()).To(BeNumerically(">=", 1), report.body)
			g.Expect(gjson.Get(report.body, `refusals.#(code=="unknown_model").side`).String()).To(Equal("request"))
			g.Expect(gjson.Get(report.body, `refusals.#(code=="sign_in_required").count`).Int()).To(BeNumerically(">=", 1), report.body)

			refused := int64(0)
			for _, bucket := range gjson.Get(report.body, `buckets.#(upstream=="")#`).Array() {
				refused += bucket.Get("refused.request").Int()
			}

			g.Expect(refused).To(BeNumerically(">=", 2), report.body)
		}).WithTimeout(time.Minute).Should(Succeed())

		// Nothing else remembers them: a refused request is no usage event.
		Expect(mineSum(user, "requests")).To(BeZero())
	})

	It("translates between the formats, with tools", func() {
		bearer := token(unique("translate"), "")

		claude := ask(bearer, "/v1/responses", `{"model":"claude-sonnet-5-5","input":"Run it. [[tool:shell {\"command\":\"ls\"}]]","tools":[`+shell+`]}`)
		Expect(claude.status).To(Equal(http.StatusOK), claude.body)
		Expect(claude.get(`output.#(type=="function_call").name`)).To(Equal("shell"))

		gpt := ask(bearer, "/v1/messages", `{"model":"gpt-6.1-sol","max_tokens":500,"messages":[{"role":"user","content":"Run it. [[tool:shell {\"command\":\"ls\"}]]"}],"tools":[{"name":"shell","input_schema":{"type":"object"}}]}`)
		Expect(gpt.status).To(Equal(http.StatusOK), gpt.body)
		Expect(gpt.get(`content.#(type=="tool_use").input.command`)).To(Equal("ls"))

		chat := ask(bearer, "/v1/chat/completions", `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"[[say:hello there]]"}]}`)
		Expect(chat.status).To(Equal(http.StatusOK), chat.body)
		Expect(chat.get("choices.0.message.content")).To(Equal("hello there"))

		stream := ask(bearer, "/v1/chat/completions", `{"model":"claude-sonnet-5-5","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		Expect(stream.status).To(Equal(http.StatusOK))
		Expect(stream.body).To(ContainSubstring("chat.completion.chunk"))
		Expect(stream.body).To(HaveSuffix("data: [DONE]\n\n"))
	})

	It("says why a request went where it went, to its owner and to admins", func() {
		user := unique("why")
		bearer := token(user, "")

		sent := ask(bearer, "/v1/responses", `{"model":"claude-sonnet-5-5","input":"[[say:hello]]"}`)
		Expect(sent.status).To(Equal(http.StatusOK), sent.body)

		var id string

		Eventually(func() string {
			id = mine(user, "/usage/events").get("items.0.requestId")

			return id
		}).ShouldNot(BeEmpty())

		decision := mine(user, "/usage/events/"+id+"/decision")
		Expect(decision.status).To(Equal(http.StatusOK), decision.body)
		Expect(decision.get("requestedModel")).To(Equal("claude-sonnet-5-5"))
		Expect(decision.get("allowed.code")).To(HavePrefix("grant_"), decision.body)
		Expect(decision.get("allowed.sentence")).NotTo(BeEmpty())
		Expect(decision.get(`candidates.#(outcome=="called")#.upstream`)).To(Equal(`["mock"]`), decision.body)
		Expect(decision.get(`candidates.#(outcome=="called").reason.code`)).NotTo(BeEmpty())
		Expect(decision.get(`candidates.#(outcome=="called").runsAs`)).NotTo(BeEmpty())
		Expect(decision.get("attempts.#")).To(Equal("1"))
		Expect(decision.get("attempts.0.status")).To(Equal("200"))
		Expect(decision.get("attempts.0.format")).To(Equal("messages"))
		Expect(decision.get(`changes.#(code=="translated").sentence`)).To(ContainSubstring(`from "responses" to "messages"`), decision.body)
		Expect(decision.get(`budgets.#(name=="weekly").settledMicros`)).NotTo(BeEmpty(), decision.body)

		// The trace holds nothing of the request.
		Expect(decision.body).NotTo(ContainSubstring("hello"))

		Expect(admin(http.MethodGet, "/usage/events/"+id+"/decision", "").status).To(Equal(http.StatusOK))
		Expect(mine(unique("stranger"), "/usage/events/"+id+"/decision").status).To(Equal(http.StatusNotFound))
	})

	// A refused request has no usage event. A replica hands its record to
	// a worker through Redis, and the same address answers for it.
	It("says why a request was refused before it started, under the ID its error carried", func() {
		user := unique("refused")

		refused := ask(token(user, ""), "/v1/messages", `{"model":"no-such-model","max_tokens":10,"messages":[{"role":"user","content":"refused-prompt"}]}`)
		Expect(refused.status).To(Equal(http.StatusNotFound), refused.body)

		id := refused.header.Get("X-Aigw-Request-Id")
		Expect(id).NotTo(BeEmpty())

		var decision answer

		Eventually(func() int {
			decision = mine(user, "/usage/events/"+id+"/decision")

			return decision.status
		}).Should(Equal(http.StatusOK), "the record of the refusal never arrived")

		Expect(decision.get("refused.code")).To(Equal("refused_other"), decision.body)
		Expect(decision.get("refused.sentence")).To(ContainSubstring("unknown_model"))
		Expect(decision.get("status")).To(Equal("404"))
		Expect(decision.get("error")).To(Equal("unknown_model"))
		Expect(decision.get("requestedModel")).To(Equal("no-such-model"))
		Expect(decision.get("attempts.#")).To(Equal("0"))
		Expect(decision.body).NotTo(ContainSubstring("refused-prompt"))

		// Nobody needs the ID to find it: the list has it, for its owner
		// and for an admin who names them.
		list := mine(user, "/refusals")
		Expect(list.status).To(Equal(http.StatusOK), list.body)
		Expect(list.get("items.#")).To(Equal("1"), list.body)
		Expect(list.get("items.0.requestId")).To(Equal(id))
		Expect(list.get("items.0.reason.code")).To(Equal("refused_other"))
		Expect(list.get("items.0.error")).To(Equal("unknown_model"))
		Expect(list.get("notListed")).To(Equal("0"))
		Expect(list.body).NotTo(ContainSubstring("refused-prompt"))

		Expect(admin(http.MethodGet, "/refusals?user="+url.QueryEscape(list.get("items.0.user")), "").get("items.0.requestId")).To(Equal(id))
		Expect(mine(unique("stranger"), "/refusals?user="+url.QueryEscape(list.get("items.0.user"))).status).To(Equal(http.StatusForbidden))

		Expect(admin(http.MethodGet, "/usage/events/"+id+"/decision", "").status).To(Equal(http.StatusOK))
		Expect(mine(unique("stranger"), "/usage/events/"+id+"/decision").status).To(Equal(http.StatusNotFound))
	})

	// The local stack keeps content, which deploy/local/aigw.yaml turns on
	// for the demo.
	It("keeps what a request carried for the readers of content, and logs each read", func() {
		user := unique("kept")
		bearer := token(user, "")

		sent := call(http.MethodPost, gatewayURL+"/v1/responses", bearer, `{"model":"claude-sonnet-5-5","input":"[[say:kept-answer]]"}`, map[string]string{"X-Upstream-Token": "kept-secret"})
		Expect(sent.status).To(Equal(http.StatusOK), sent.body)

		var id string

		// A worker stores the content a moment after the event.
		Eventually(func() string {
			events := mine(user, "/usage/events")
			id = events.get("items.0.requestId")

			return events.get("items.0.content")
		}).Should(Equal("restricted"), "the owner is told that it is kept, and can't open it")

		Expect(mine(user, "/usage/events").body).NotTo(ContainSubstring("kept-answer"), "the list never carries a body")
		Expect(mine(user, "/me").get("contentStorage.retentionHours")).To(Equal("72"))
		Expect(mine(user, "/usage/events/"+id+"/content").status).To(Equal(http.StatusForbidden))

		content := admin(http.MethodGet, "/usage/events/"+id+"/content", "")
		Expect(content.status).To(Equal(http.StatusOK), content.body)
		Expect(content.get("sent.format")).To(Equal("responses"))
		Expect(content.get("sent.body")).To(ContainSubstring("[[say:kept-answer]]"))
		Expect(content.get("forwarded.format")).To(Equal("messages"), content.body)
		Expect(content.get("forwarded.body")).To(ContainSubstring("[[say:kept-answer]]"))
		Expect(content.get("answer.body")).To(ContainSubstring("kept-answer"), content.body)
		Expect(content.get("sent.headers.Content-Type")).NotTo(BeEmpty(), content.body)
		Expect(content.body).NotTo(ContainSubstring("kept-secret"), "no credential is kept")
		Expect(content.body).NotTo(ContainSubstring(bearer))

		audit := admin(http.MethodGet, "/audit", "")
		Expect(audit.get(`items.#(target=="`+id+`").action`)).To(Equal("content.read"), audit.body)
		Expect(audit.get(`items.#(target=="` + id + `").actor`)).NotTo(BeEmpty())
	})

	It("says which upstreams are the fake provider", func() {
		list := admin(http.MethodGet, "/upstreams", "")
		Expect(list.status).To(Equal(http.StatusOK))
		Expect(list.get(`items.#(name=="mock").mock`)).To(Equal("true"))
		Expect(list.get(`items.#(name=="mock-bedrock").mock`)).To(Equal("true"))
		Expect(list.get(`items.#(name=="anthropic").mock`)).To(Equal("false"), "a real provider bills its requests")
	})

	It("keeps the tags of a request and finds it by one of them", func() {
		user, tag := unique("tagger"), fmt.Sprintf("run-%d", time.Now().UnixNano())
		bearer := token(user, "")

		tagged := call(http.MethodPost, gatewayURL+"/v1/messages", bearer, prompt("claude-sonnet-5-5", ""), map[string]string{
			"X-Aigw-Tags": "ci, " + tag + ", <not a tag>", "X-Litellm-Tags": "team-a",
		})
		Expect(tagged.status).To(Equal(http.StatusOK), tagged.body)
		Expect(ask(bearer, "/v1/messages", prompt("claude-sonnet-5-5", "")).status).To(Equal(http.StatusOK))

		found := func(expression string) answer { return mine(user, "/usage/events?q="+url.QueryEscape(expression)) }

		Eventually(func() string { return found(fmt.Sprintf("%q in tags", tag)).get("items.#") }).Should(Equal("1"))
		Expect(found(fmt.Sprintf("%q in tags", tag)).get("items.0.tags")).To(Equal(`["ci","` + tag + `","team-a"]`))
		Expect(found(`"ci" in tags`).get("items.#")).To(Equal("1"), "the request without tags isn't found")
		Expect(mine(user, "/usage/events").get("items.#")).To(Equal("2"))
	})

	It("keeps the subagents of a Codex session in it, each with its name and the agent that started it", func() {
		user := unique("codex-agents")
		bearer := token(user, "")
		session, tests, unit, review := unique("session"), unique("thread-tests"), unique("thread-unit"), unique("thread-review")

		// The headers Codex 0.179.0 sends, as pkg/identity/client/testdata/codex.json holds them.
		send := func(thread string, more map[string]string) answer {
			header := map[string]string{"User-Agent": "codex_exec/0.179.0 (Mac OS 26.2.0; arm64)", "Originator": "codex_exec", "Session-Id": session, "Thread-Id": thread}
			maps.Copy(header, more)

			return call(http.MethodPost, gatewayURL+"/v1/responses", bearer, `{"model":"gpt-6.1-sol","input":"hello"}`, header)
		}

		Expect(send(session, nil).status).To(Equal(http.StatusOK))
		Expect(send(tests, map[string]string{
			"X-Codex-Parent-Thread-Id": session, "X-Openai-Subagent": "collab_spawn", "X-Codex-Turn-Metadata": `{"agent_name":"/root/tests"}`,
		}).status).To(Equal(http.StatusOK))
		Expect(send(unit, map[string]string{
			"X-Codex-Parent-Thread-Id": tests, "X-Openai-Subagent": "collab_spawn", "X-Codex-Turn-Metadata": `{"agent_name":"/root/tests/unit"}`,
		}).status).To(Equal(http.StatusOK))
		Expect(send(review, map[string]string{"X-Codex-Parent-Thread-Id": session, "X-Openai-Subagent": "review"}).status).To(Equal(http.StatusOK))

		detail := func() answer { return mine(user, "/sessions/"+session) }
		agent := func(thread, field string) string {
			return detail().get(fmt.Sprintf(`events.#(agent==%q).%s`, thread, field))
		}

		Eventually(func() string { return detail().get("events.#") }).Should(Equal("4"), "all four requests are one session")
		Expect(gjson.Get(detail().body, "events.#.agent").Array()).To(HaveLen(3), "only the first request is the main agent's")
		Expect(agent(tests, "agentName") + " " + agent(tests, "agentParent")).To(Equal("/root/tests "))
		Expect(agent(unit, "agentName") + " " + agent(unit, "agentParent")).To(Equal("/root/tests/unit " + tests))
		Expect(agent(review, "agentName") + " " + agent(review, "agentParent")).To(Equal("review "))
	})

	It("lists an alias that has a name of its own, and answers under it", func() {
		bearer := token(unique("alias"), "sales")

		list := call(http.MethodGet, gatewayURL+"/v1/models?limit=1000", bearer, "", map[string]string{"anthropic-version": "2023-06-01"})
		Expect(list.status).To(Equal(http.StatusOK))
		Expect(list.get(`data.#(id=="haiku").display_name`)).To(Equal("Haiku (latest)"))
		Expect(list.get(`data.#(id=="haiku").alias_of`)).To(Equal("claude-haiku-5-5"))
		Expect(gjson.Get(list.body, `data.#(id=="claude-opus-5")`).Exists()).To(BeFalse(), "an alias without a name of its own isn't listed")

		info := call(http.MethodGet, gatewayURL+"/model/info", bearer, "", nil)
		Expect(info.get(`data.#(model_name=="haiku").model_info.alias_of`)).To(Equal("claude-haiku-5-5"))
		Expect(info.get(`data.#(model_name=="haiku").model_info.priority`)).To(Equal("100"))

		hub := call(http.MethodGet, adminURL+"/api/v1/models", bearer, "", nil)
		Expect(hub.get(`items.#(name=="haiku").aliasOf`)).To(Equal("claude-haiku-5-5"))

		answered := ask(bearer, "/v1/messages", prompt("haiku", ""))
		Expect(answered.status).To(Equal(http.StatusOK), answered.body)
	})

	It("adds cache points where it is told to, and the second turn reads the cache", func() {
		bearer := token(unique("cacher"), "")
		topic := fmt.Sprintf("Question %d.", time.Now().UnixNano())

		// The fake provider of the Claude models reports the same usage for
		// every call. For this spec it measures, and caches what is marked.
		before := control(http.MethodGet, "/control/behavior", "")
		DeferCleanup(func() { control(http.MethodPut, "/control/behavior", before) })
		control(http.MethodPut, "/control/behavior", `{"fixedUsage":false}`)

		// No `cache_control` anywhere: the upstream model has `promptCache.inject`.
		const head = `{"model":"claude-haiku-5-5","max_tokens":10,"system":"Be brief.","messages":[`
		first := `{"role":"user","content":` + strconv.Quote(topic) + `}`

		one := ask(bearer, "/v1/messages", head+first+`]}`)
		Expect(one.status).To(Equal(http.StatusOK), one.body)
		Expect(gjson.Get(one.body, "usage.cache_creation_input_tokens").Int()).To(BeNumerically(">", 0), one.body)
		Expect(gjson.Get(one.body, "usage.cache_read_input_tokens").Int()).To(BeZero(), one.body)

		two := ask(bearer, "/v1/messages", head+first+`,{"role":"assistant","content":"Answer."},{"role":"user","content":"And then?"}]}`)
		Expect(two.status).To(Equal(http.StatusOK), two.body)
		Expect(gjson.Get(two.body, "usage.cache_read_input_tokens").Int()).To(BeNumerically(">", 0), "the first turn is read from the cache: "+two.body)

		// The same model without the option, for comparison: sonnet has none.
		plain := ask(bearer, "/v1/messages", strings.Replace(head, "claude-haiku-5-5", "claude-sonnet-5-5", 1)+first+`]}`)
		Expect(gjson.Get(plain.body, "usage.cache_creation_input_tokens").Int()).To(BeZero(), plain.body)
	})

	It("answers decisions and picks a model for auto", func() {
		bearer := token(unique("auto"), "")

		decision := ask(bearer, "/v1/systemone", `{"model":"decision-1","state":{"text":"Buy now!"},"questions":{"spam":{"type":"boolean"}}}`)
		Expect(decision.status).To(Equal(http.StatusOK), decision.body)

		short := ask(bearer, "/v1/messages", prompt("auto", ""))
		Expect(short.get("model")).To(Equal("claude-haiku-5-5"))

		long := ask(bearer, "/v1/messages", fmt.Sprintf(`{"model":"auto","max_tokens":10,"messages":[{"role":"user","content":%q}]}`, strings.Repeat("long ", 2000)))
		Expect(long.get("model")).To(Equal("claude-sonnet-5-5"))
	})

	It("searches the web for Codex, whatever format the model has", func() {
		for _, model := range []string{"gpt-6.1-sol", "claude-sonnet-5-5"} {
			bearer := token(unique("codexsearch"), "")
			query := unique("codex news")

			asked := `{"type":"message","role":"user","content":"[[search:` + query + `]]"}`
			head := `{"model":"` + model + `","store":false,"include":["reasoning.encrypted_content"],"tools":[{"type":"web_search","external_web_access":false}],"input":[` + asked

			got := ask(bearer, "/v1/responses", head+`]}`)
			Expect(got.status).To(Equal(http.StatusOK), got.body)
			Expect(got.get(`output.#(type=="web_search_call").action.query`)).To(Equal(query))
			Expect(got.body).To(ContainSubstring("https://example.com/"))
			Expect(got.body).NotTo(ContainSubstring("search_web"))
			Expect(control(http.MethodGet, "/control/searches", "")).To(ContainSubstring(query))

			next := ask(bearer, "/v1/responses", head+","+strings.Trim(got.get("output"), "[]")+`,{"type":"message","role":"user","content":"[[say:thanks]]"}]}`)
			Expect(next.status).To(Equal(http.StatusOK), next.body)
		}
	})

	It("answers the searches that Codex runs itself", func() {
		user := unique("codexrun")
		bearer := token(user, "")
		query := unique("standalone news")

		got := ask(bearer, "/v1/alpha/search", `{"id":"s1","model":"gpt-6.1-sol","input":"What is new?","commands":{"search_query":[{"q":"`+query+`"}]},"settings":{"external_web_access":false}}`)
		Expect(got.status).To(Equal(http.StatusOK), got.body)
		Expect(got.get("output")).To(ContainSubstring("https://example.com/"))
		Expect(control(http.MethodGet, "/control/searches", "")).To(ContainSubstring(query))

		// The event has what the search cost, and its decision says what ran.
		var event answer

		Eventually(func() string {
			event = mine(user, "/usage/events")

			return event.get("items.0.requestId")
		}).ShouldNot(BeEmpty())

		Expect(event.get("items.0.costMicros")).To(Equal("10000"), event.body)

		decision := mine(user, "/usage/events/"+event.get("items.0.requestId")+"/decision")
		Expect(decision.get(`changes.#(code=="web_search_only").sentence`)).To(ContainSubstring("ran for the client: 1."), decision.body)
		Expect(decision.get("candidates.#")).To(Equal("0"), decision.body)
	})

	It("searches the web for a provider that can't", func() {
		user := unique("search")
		bearer := token(user, "")

		got := ask(bearer, "/v1/messages", `{"model":"claude-sonnet-5-5","max_tokens":1000,"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":3}],"messages":[{"role":"user","content":"[[search:gateway news]]"}]}`)
		Expect(got.status).To(Equal(http.StatusOK), got.body)
		Expect(got.get(`content.#(type=="server_tool_use").input.query`)).To(Equal("gateway news"))
		Expect(got.get(`content.#(type=="web_search_tool_result").content.0.url`)).To(HavePrefix("https://example.com/"))
		Expect(got.get("usage.server_tool_use.web_search_requests")).To(Equal("1"))
		Expect(control(http.MethodGet, "/control/searches", "")).To(ContainSubstring("gateway news"))

		// The request's trace says that the gateway did the searching.
		var id string

		Eventually(func() string {
			id = mine(user, "/usage/events").get("items.0.requestId")

			return id
		}).ShouldNot(BeEmpty())

		decision := mine(user, "/usage/events/"+id+"/decision")
		Expect(decision.get(`changes.#(code=="web_search_intercepted").sentence`)).To(ContainSubstring("the upstream has none: 1."), decision.body)
	})
})
