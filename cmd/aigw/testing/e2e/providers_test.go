//go:build e2e

package e2e_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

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

	DescribeTable("a Codex session survives the outage of either provider", func(first, second string) {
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

	It("answers decisions and picks a model for auto", func() {
		bearer := token(unique("auto"), "")

		decision := ask(bearer, "/v1/systemone", `{"model":"decision-1","state":{"text":"Buy now!"},"questions":{"spam":{"type":"boolean"}}}`)
		Expect(decision.status).To(Equal(http.StatusOK), decision.body)

		short := ask(bearer, "/v1/messages", prompt("auto", ""))
		Expect(short.get("model")).To(Equal("claude-haiku-5-5"))

		long := ask(bearer, "/v1/messages", fmt.Sprintf(`{"model":"auto","max_tokens":10,"messages":[{"role":"user","content":%q}]}`, strings.Repeat("long ", 2000)))
		Expect(long.get("model")).To(Equal("claude-sonnet-5-5"))
	})

	It("searches the web for a provider that can't", func() {
		bearer := token(unique("search"), "")

		got := ask(bearer, "/v1/messages", `{"model":"claude-sonnet-5-5","max_tokens":1000,"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":3}],"messages":[{"role":"user","content":"[[search:gateway news]]"}]}`)
		Expect(got.status).To(Equal(http.StatusOK), got.body)
		Expect(got.get(`content.#(type=="server_tool_use").input.query`)).To(Equal("gateway news"))
		Expect(got.get(`content.#(type=="web_search_tool_result").content.0.url`)).To(HavePrefix("https://example.com/"))
		Expect(got.get("usage.server_tool_use.web_search_requests")).To(Equal("1"))
		Expect(control(http.MethodGet, "/control/searches", "")).To(ContainSubstring("gateway news"))
	})
})
