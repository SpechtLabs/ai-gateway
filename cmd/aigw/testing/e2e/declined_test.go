//go:build e2e

package e2e_test

import (
	"net/http"
	"net/url"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/tidwall/gjson"
)

// Claude declines some requests without an error: the status is 200 and
// the reason to stop is `refusal`. A request can list models to ask then,
// which only Anthropic's own API does by itself. The stack's providers
// don't, so the gateway asks them.
var _ = Describe("a model that declines", func() {
	// asked counts the calls for one prompt that reached the mock.
	asked := func(marker string) []string {
		var models []string

		for _, call := range gjson.Parse(control(http.MethodGet, "/control/requests?contains="+url.QueryEscape(marker), "")).Array() {
			if call.Get("contains").Bool() {
				models = append(models, call.Get("model").String())
			}
		}

		return models
	}

	request := func(marker, refuse, more string) string {
		return `{"model":"claude-opus-5-5","max_tokens":64,"fallbacks":[{"model":"claude-sonnet-5-5"},{"model":"claude-haiku-5-5"}],` + more +
			`"messages":[{"role":"user","content":"[[refuse:` + refuse + `]] [[say:Start with bounds checks.]] ` + marker + `"}]}`
	}

	It("is followed by the next model of the request's list", func() {
		user, marker := unique("declined"), unique("marker")

		answered := ask(token(user, ""), "/v1/messages", request(marker, "opus", ""))
		Expect(answered.status).To(Equal(http.StatusOK), answered.body)
		Expect(answered.get("stop_reason")).To(Equal("end_turn"), answered.body)
		Expect(answered.get("content.0.type")).To(Equal("fallback"))
		Expect(answered.get("content.0.from.model")).To(Equal("claude-opus-5-5"))
		Expect(answered.get("content.0.to.model")).To(Equal("claude-sonnet-5-5"))
		Expect(answered.get("content.0.trigger.category")).To(Equal("cyber"))
		Expect(answered.get("content.1.text")).To(Equal("Start with bounds checks."))
		Expect(answered.get("usage.iterations.#.type")).To(Equal(`["message","fallback_message"]`))
		Expect(answered.header.Values("X-Aigw-Fallback-Request-Id")).To(HaveLen(1))

		Expect(asked(marker)).To(HaveLen(2), "the mock was asked once for each model")

		// Each model is a request of its own in the usage, at its own price.
		Eventually(func() string { return gjson.Get(mine(user, "/usage/events").body, "items.#.model").String() }).
			Should(And(ContainSubstring("claude-opus-5-5"), ContainSubstring("claude-sonnet-5-5")))
	})

	It("is followed in a stream, before the client saw anything", func() {
		marker := unique("marker")

		answered := ask(token(unique("declined"), ""), "/v1/messages", request(marker, "opus", `"stream":true,`))
		Expect(answered.status).To(Equal(http.StatusOK), answered.body)

		var kinds []string

		for event := range strings.SplitSeq(answered.body, "\n\n") {
			_, data, _ := strings.Cut(event, "data: ")

			switch gjson.Get(data, "type").String() {
			case "content_block_start":
				kinds = append(kinds, gjson.Get(data, "index").String()+":"+gjson.Get(data, "content_block.type").String())
			case "message_delta":
				Expect(gjson.Get(data, "delta.stop_reason").String()).To(Equal("end_turn"), "the client never sees the refusal")
				Expect(gjson.Get(data, "usage.iterations.#").Int()).To(BeEquivalentTo(2))
			}
		}

		Expect(kinds).To(Equal([]string{"0:fallback", "1:text"}))
		Expect(strings.Count(answered.body, "message_start")).To(Equal(2), "one event, whose name and type both say so")
	})

	It("ends with the last refusal when every model declines", func() {
		marker := unique("marker")

		answered := ask(token(unique("declined"), ""), "/v1/messages", request(marker, "claude", ""))
		Expect(answered.status).To(Equal(http.StatusOK), answered.body)
		Expect(answered.get("stop_reason")).To(Equal("refusal"))
		Expect(answered.get("content.#.type")).To(Equal(`["fallback","fallback"]`))
		Expect(answered.get("content.1.to.model")).To(Equal("claude-haiku-5-5"))
		Expect(asked(marker)).To(HaveLen(3))
	})

	It("is passed on as it is without a list", func() {
		marker := unique("marker")

		body := strings.Replace(request(marker, "opus", ""), `"fallbacks":[{"model":"claude-sonnet-5-5"},{"model":"claude-haiku-5-5"}],`, "", 1)
		answered := ask(token(unique("declined"), ""), "/v1/messages", body)
		Expect(answered.status).To(Equal(http.StatusOK), answered.body)
		Expect(answered.get("stop_reason")).To(Equal("refusal"))
		Expect(answered.get("stop_details.category")).To(Equal("cyber"))
		Expect(gjson.Get(answered.body, "content.#").Int()).To(BeZero())
		Expect(asked(marker)).To(HaveLen(1))
	})
})
