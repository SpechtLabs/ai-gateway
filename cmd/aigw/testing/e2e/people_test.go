//go:build e2e

package e2e_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/redis/go-redis/v9"
	"github.com/tidwall/gjson"
)

var _ = Describe("people", Ordered, func() {
	BeforeAll(func() { control(http.MethodPost, "/control/reset", "") })

	It("moves models and budgets with the group in the next token", func() {
		user := unique("mover")
		limit := func(groups string) float64 {
			list := call(http.MethodGet, adminURL+"/api/v1/budgets/me", token(user, groups), "", nil)

			return gjson.Get(list.body, `items.#(name=="weekly").limitMicros`).Float() / 1e6
		}
		fable := func(groups string) int {
			return ask(token(user, groups), "/v1/messages", prompt("claude-fable-5-2", "")).status
		}

		Expect(fable("sales")).To(Equal(http.StatusForbidden))
		Expect(limit("sales")).To(BeEquivalentTo(100))
		Eventually(fable).WithArguments("engineering").Should(Equal(http.StatusOK))
		Expect(limit("engineering")).To(BeEquivalentTo(600))
		Expect(fable("sales")).To(Equal(http.StatusForbidden))
		Expect(limit("sales")).To(BeEquivalentTo(100))
	})

	It("stops a blocked user within seconds, and lets them in again", func() {
		user := unique("blocked")
		status := func() int { return ask(token(user, ""), "/v1/messages", prompt("claude-sonnet-5-5", "")).status }

		Expect(status()).To(Equal(http.StatusOK))
		Eventually(func() int {
			return admin(http.MethodPost, "/users/mock:"+user+"/block", `{"reason":"left the company"}`).status
		}).Should(BeNumerically("<", 300))
		Eventually(status).Should(Equal(http.StatusForbidden))
		Expect(admin(http.MethodDelete, "/users/mock:"+user+"/block", "").status).To(BeNumerically("<", 300))
		Eventually(status).Should(Equal(http.StatusOK))
	})

	It("stops at the budget of the limits file, until an admin raises it", func() {
		status := func() answer { return ask(token("tiny", ""), "/v1/messages", prompt("claude-sonnet-5-5", "")) }

		Eventually(func() int { return status().status }).Should(Equal(http.StatusTooManyRequests))

		refused := status()
		Expect(refused.body).To(ContainSubstring("budget"))
		Expect(refused.header.Get("X-Should-Retry")).To(Equal("false"))

		grant := admin(http.MethodPost, "/grants", `{"user":"mock:tiny","budget":"weekly","amountMicros":5000000,"reason":"demo"}`)
		Expect(grant.status).To(BeNumerically("<", 300), grant.body)
		Expect(status().status).To(Equal(http.StatusOK))
		Expect(admin(http.MethodDelete, "/grants/"+grant.get("id"), "").status).To(BeNumerically("<", 300))
		Expect(status().status).To(Equal(http.StatusTooManyRequests))
	})

	It("gives nobody a fresh budget when Redis loses everything", func(ctx SpecContext) {
		user := unique("restored")
		Expect(ask(token(user, ""), "/v1/messages", prompt("claude-sonnet-5-5", "")).status).To(Equal(http.StatusOK))

		stored := func() int64 { return gjson.Get(mine(user, "/usage/summary").body, "items.0.costMicros").Int() }
		Eventually(stored).Should(BeNumerically(">", 0))

		before := spentBy(user)
		Expect(before).To(Equal(stored()))

		store := redis.NewClient(&redis.Options{Addr: redisAddr})
		DeferCleanup(store.Close)
		Expect(store.FlushAll(ctx).Err()).NotTo(HaveOccurred())

		Eventually(func() int64 { return spentBy(user) }).Should(Equal(before))
		Eventually(func() int { return ask(token(user, ""), "/v1/messages", prompt("claude-sonnet-5-5", "")).status }).Should(Equal(http.StatusOK))
		Eventually(func() int64 { return spentBy(user) }).Should(BeNumerically(">", before))
	})

	It("finds one expensive session", func() {
		user := unique("finder")
		bearer := token(user, "")

		// Claude Code sends its session in this header.
		for _, session := range []string{"cheap", "expensive"} {
			times := map[string]int{"cheap": 1, "expensive": 4}[session]
			for range times {
				Expect(call(http.MethodPost, gatewayURL+"/v1/messages", bearer, prompt("claude-opus-5-5", ""), map[string]string{
					"X-Claude-Code-Session-Id": session, "User-Agent": "claude-cli/2.1.345 (external, cli)",
				}).status).To(Equal(http.StatusOK))
			}
		}

		Eventually(func() string { return mine(user, "/sessions?q=session.cost+%3E+0.003").get("items.#.requests") }).Should(Equal("[4]"))

		list := mine(user, "/sessions?q=session.cost+%3E+0.003")
		Expect(list.get("items.0.client")).To(Equal("claude-code"))
		Expect(mine(unique("stranger"), "/sessions").get("items.#")).To(Equal("0"))
	})
})
