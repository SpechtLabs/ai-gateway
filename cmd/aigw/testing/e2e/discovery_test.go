//go:build e2e

package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/tidwall/gjson"
)

var _ = Describe("one address", func() {
	It("serves the web UI and its API next to the inference API", func() {
		page := call(http.MethodGet, gatewayURL+"/ui/", "", "", nil)
		Expect(page.status).To(Equal(http.StatusOK))
		Expect(page.body).To(ContainSubstring("<html"))

		me := call(http.MethodGet, gatewayURL+"/api/v1/me", token(unique("one"), "engineering"), "", nil)
		Expect(me.status).To(Equal(http.StatusOK))
		Expect(gjson.Get(me.body, "role").String()).To(Equal("user"))

		Expect(ask(token(unique("one"), "engineering"), "/v1/messages", prompt("claude-sonnet-5-5", "")).status).To(Equal(http.StatusOK))
	})

	It("tells programs how to sign in, and strangers nothing else", func() {
		document := call(http.MethodGet, gatewayURL+"/.well-known/ai-gateway", "", "", nil)
		Expect(document.status).To(Equal(http.StatusOK))
		Expect(gjson.Get(document.body, "gateway").String()).NotTo(BeEmpty())
		Expect(document.body).NotTo(ContainSubstring("claude"))
		Expect(gjson.Get(document.body, "version").Exists()).To(BeFalse())

		for _, path := range []string{"/v1/models", "/v1/models?client_version=0.179.0", "/api/v1/models", "/api/v1/connect"} {
			stranger := call(http.MethodGet, gatewayURL+path, "", "", nil)
			Expect(stranger.status).To(Equal(http.StatusUnauthorized), path)
			Expect(stranger.body).NotTo(ContainSubstring("claude"), path)
		}
	})

	It("lists the models of a person for Claude Code, Codex and the hub", func() {
		bearer := token(unique("lister"), "sales")

		claude := call(http.MethodGet, gatewayURL+"/v1/models?limit=1000", bearer, "", map[string]string{"anthropic-version": "2023-06-01"})
		Expect(claude.status).To(Equal(http.StatusOK))
		Expect(gjson.Get(claude.body, `data.#(id=="claude-sonnet-5-5").display_name`).String()).To(Equal("Claude Sonnet 5.5"))
		Expect(gjson.Get(claude.body, `data.#(id=="claude-fable-5-2")`).Exists()).To(BeFalse(), "sales may not use Fable")

		codex := call(http.MethodGet, gatewayURL+"/v1/models?client_version=0.179.0", token(unique("coder"), "engineering"), "", nil)
		Expect(codex.status).To(Equal(http.StatusOK))
		Expect(gjson.Get(codex.body, "models.0.slug").String()).To(Equal("gpt-6.1-sol"), "the default for Codex comes first")
		Expect(gjson.Get(codex.body, "models.0.base_instructions").String()).NotTo(BeEmpty())

		hub := call(http.MethodGet, gatewayURL+"/api/v1/models?all=true", bearer, "", nil)
		Expect(hub.status).To(Equal(http.StatusOK))
		Expect(gjson.Get(hub.body, `items.#(name=="claude-fable-5-2").allowed`).Bool()).To(BeFalse())
		Expect(gjson.Get(hub.body, `items.#(name=="claude-sonnet-5-5").route.0.modelId`).Exists()).To(BeFalse(), "only operators see where a model runs")
	})
})
