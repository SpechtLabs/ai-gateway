//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/tidwall/gjson"
)

var _ = Describe("guards", func() {
	BeforeEach(func() {
		control(http.MethodPost, "/control/reset", "")
		DeferCleanup(func() { control(http.MethodPost, "/control/reset", "") })
	})

	It("tells an old Claude Code to update", func() {
		bearer := token(unique("old"), "")
		send := func(version string) answer {
			return call(http.MethodPost, gatewayURL+"/v1/messages", bearer, prompt("claude-sonnet-5-5", ""), map[string]string{"User-Agent": "claude-cli/" + version + " (external, cli)"})
		}

		old := send("2.1.100")
		Expect(old.status).To(Equal(http.StatusForbidden))
		Expect(old.get("error.message")).To(ContainSubstring("claude update"))
		Expect(send("2.1.345").status).To(Equal(http.StatusOK))
	})

	It("survives a body of brackets", func() {
		bearer := token(unique("nested"), "")

		for range 4 {
			refused := ask(bearer, "/v1/messages", `{"model":"claude-sonnet-5-5","max_tokens":10,"messages":`+strings.Repeat("[", 33<<20))
			Expect(refused.status).To(Equal(http.StatusBadRequest), refused.body)
		}

		Expect(ask(bearer, "/v1/messages", prompt("claude-sonnet-5-5", "")).status).To(Equal(http.StatusOK))
	})

	It("never lets a planted secret leave", func() {
		user := unique("leaky")
		bearer := token(user, "")
		secret := "ghp_" + strings.Repeat("a1B2c3D4e5", 4)[:36]
		ask := func(text string) answer {
			return ask(bearer, "/v1/messages", fmt.Sprintf(`{"model":"claude-sonnet-5-5","max_tokens":10,"messages":[{"role":"user","content":%q}]}`, text))
		}

		redacted := ask("my token is " + secret)
		Expect(redacted.status).To(Equal(http.StatusOK), redacted.body)
		Expect(control(http.MethodGet, "/control/requests?contains="+secret, "")).NotTo(ContainSubstring(`"contains":true`))
		Expect(control(http.MethodGet, "/control/requests?contains=REDACTED", "")).To(ContainSubstring(`"contains":true`))

		blocked := ask("-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat("MIIEowIBAAKCAQEA7bq1", 20) + "\n-----END RSA PRIVATE KEY-----")
		Expect(blocked.status).To(Equal(http.StatusForbidden), blocked.body)
		Expect(blocked.get("error.message")).To(ContainSubstring("private key"))

		Eventually(func() string { return mine(user, "/usage/events").body }).Should(ContainSubstring("github-token"))
		Expect(mine(user, "/usage/events").body).NotTo(ContainSubstring(secret))
	})
})

// plant restarts the candidate with another output price for Sonnet.
func plant(ctx context.Context, price string) {
	GinkgoHelper()

	command := exec.CommandContext(ctx, "docker", "compose", "-f", compose, "up", "-d", "--no-build", "--no-deps", "--wait", "candidate")
	command.Env = append(os.Environ(), "AIGW_CANDIDATE_SONNET_OUTPUT="+price)

	output, runErr := command.CombinedOutput()
	Expect(runErr).NotTo(HaveOccurred(), string(output))

	// It is ready once it can check proofs and tokens.
	time.Sleep(3 * time.Second)
}

var _ = Describe("shadow mode", Ordered, func() {
	run := func() {
		started := admin(http.MethodPost, "/shadow/runs", `{"tag":"candidate","mode":"replay","samplePercent":100,"durationSeconds":60}`)
		Expect(started.status).To(BeNumerically("<", 300), started.body)
		DeferCleanup(func() { admin(http.MethodDelete, "/shadow/runs/"+started.get("id"), "") })
		// Every replica has to notice.
		time.Sleep(5 * time.Second)
	}
	report := func() gjson.Result { return gjson.Get(admin(http.MethodGet, "/shadow/reports", "").body, "items.0") }

	traffic := func(user string) {
		bearer := token(user, "")

		for range 5 {
			Expect(ask(bearer, "/v1/messages", prompt("claude-sonnet-5-5", `,"stream":true`)).status).To(Equal(http.StatusOK))
			Expect(ask(bearer, "/v1/responses", `{"model":"gpt-6.1-sol","input":"hello"}`).status).To(Equal(http.StatusOK))
		}
	}

	BeforeEach(func() { control(http.MethodPost, "/control/reset", "") })

	It("finds no difference in the same version, and costs nobody anything", func() {
		user := unique("shadow")
		run()
		traffic(user)

		Eventually(func() int64 { return report().Get("compared").Int() }).Should(BeEquivalentTo(10))
		Expect(report().Get("identical").Int()).To(BeEquivalentTo(10), report().Raw)

		// Exactly the live requests are in the usage, and their sum is the spend.
		Eventually(func() int64 { return mineSum(user, "requests") }).Should(BeEquivalentTo(10))
		Expect(spentBy(user)).To(Equal(mineSum(user, "costMicros")))
	})

	It("finds a planted cost bug", func(ctx SpecContext) {
		plant(ctx, "12")
		DeferCleanup(func(ctx SpecContext) { plant(ctx, "10") })
		run()
		traffic(unique("bug"))

		Eventually(func() int64 { return report().Get("compared").Int() }).Should(BeEquivalentTo(10))
		Expect(report().Get("identical").Int()).To(BeEquivalentTo(5), report().Raw)
		Expect(report().Get("differences.#").Int()).To(BeEquivalentTo(1), report().Raw)
		Expect(report().Get("differences.0.type").String()).To(Equal("cost"))
		Expect(report().Get("differences.0.summary").String()).To(HavePrefix("claude-sonnet-5-5, +"))
	}, SpecTimeout(3*time.Minute))
})
