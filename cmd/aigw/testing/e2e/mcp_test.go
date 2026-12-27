//go:build e2e

package e2e_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/tidwall/gjson"
)

// stateless is the revision of MCP without sessions.
const stateless = "2026-07-28"

const metaOfModern = `"_meta":{"io.modelcontextprotocol/protocolVersion":"` + stateless + `","io.modelcontextprotocol/clientCapabilities":{}}`

// last returns the last message of an answer, which is a JSON document or
// a stream of them.
func last(body string) string {
	message := body

	for line := range strings.SplitSeq(body, "\n") {
		if data, isData := strings.CutPrefix(line, "data: "); isData {
			message = data
		}
	}

	return message
}

// modernMCP sends a request of the stateless revision. params is what
// stands in `params` beside `_meta`, with a trailing comma, or empty.
func modernMCP(bearer, path, method, params string) answer {
	sent := call(http.MethodPost, gatewayURL+path, bearer, `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{`+params+metaOfModern+`}}`,
		map[string]string{"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": stateless, "Mcp-Method": method})
	sent.body = last(sent.body)

	return sent
}

// olderMCP sends a request of a revision with sessions.
func olderMCP(bearer, path, session, message string) answer {
	sent := call(http.MethodPost, gatewayURL+path, bearer, message,
		map[string]string{"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-06-18", "Mcp-Session-Id": session})
	sent.body = last(sent.body)

	return sent
}

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"1"}}}`

// echo calls the tool `echo` under a name and returns what came back.
func echo(bearer, path, tool, text string) answer {
	return modernMCP(bearer, path, "tools/call", `"name":"`+tool+`","arguments":{"text":"`+text+`"},`)
}

// said is the text of a tool's answer.
func said(sent answer) string { return sent.get("result.content.0.text") }

// names are the names of the tools in a list.
func names(sent answer) []string {
	listed := gjson.Get(sent.body, "result.tools.#.name").Array()
	found := make([]string, 0, len(listed))

	for _, name := range listed {
		found = append(found, name.String())
	}

	return found
}

// listening opens the stream on which a modern client waits for news of
// its tools, and returns its messages. The stream closes with the spec.
func listening(ctx context.Context, bearer, path string) <-chan string {
	GinkgoHelper()

	body := `{"jsonrpc":"2.0","id":9,"method":"subscriptions/listen","params":{"notifications":{"toolsListChanged":true},` + metaOfModern + `}}`
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, gatewayURL+path, strings.NewReader(body))
	Expect(requestErr).NotTo(HaveOccurred())

	request.Header.Set("Authorization", "Bearer "+bearer)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("MCP-Protocol-Version", stateless)
	request.Header.Set("Mcp-Method", "subscriptions/listen")

	// No timeout: the stream stays open.
	response, sendErr := (&http.Client{}).Do(request)
	Expect(sendErr).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(http.StatusOK))

	messages := make(chan string, 64)

	go func() {
		defer GinkgoRecover()
		defer close(messages)
		defer func() { _ = response.Body.Close() }()

		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			if data, isData := strings.CutPrefix(scanner.Text(), "data: "); isData {
				messages <- data
			}
		}
	}()

	return messages
}

var _ = Describe("MCP servers", func() {
	var eva string

	BeforeEach(func() {
		eva = token(unique("mcp"), "engineering,oncall")

		// A spec that ran before may have emptied Redis or started new
		// replicas. A replica says every ten seconds which key it signs
		// with, and until then the signed server refuses its tokens.
		Eventually(func(g Gomega) {
			for range 6 {
				g.Expect(said(echo(eva, "/mcp/signed", "echo", "ready"))).To(ContainSubstring("ready"))
			}

			g.Expect(names(modernMCP(eva, "/mcp", "tools/list", ""))).To(ContainElement("signed_echo"))
		}).WithTimeout(time.Minute).WithPolling(500 * time.Millisecond).Should(Succeed())
	})

	It("tells nobody without a sign-in what is there", func() {
		for _, path := range []string{"/mcp/modern", "/mcp", "/mcp?tools=search", "/v0.1/servers"} {
			method := http.MethodPost
			if path == "/v0.1/servers" {
				method = http.MethodGet
			}

			refused := call(method, gatewayURL+path, "junk", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
			Expect(refused.status).To(Equal(http.StatusUnauthorized), path)
			Expect(refused.body).NotTo(Or(ContainSubstring("echo"), ContainSubstring("Mock,")), path)
		}
	})

	It("answers a client of either generation on every replica", func() {
		first := modernMCP(eva, "/mcp/legacy", "tools/list", "")
		Expect(first.status).To(Equal(http.StatusOK), first.body)
		Expect(names(first)).To(ContainElements("echo", "whoami"))

		// Six requests reach all three replicas behind the load balancer.
		for range 6 {
			Expect(modernMCP(eva, "/mcp/legacy", "tools/list", "").body).To(Equal(first.body))
		}

		for _, server := range []string{"legacy", "older", "signed"} {
			for range 3 {
				marker := unique(server)
				Expect(said(echo(eva, "/mcp/"+server, "echo", marker))).To(ContainSubstring(marker), server)
			}
		}

		// An older client opens a session once, and every replica knows it.
		opened := olderMCP(eva, "/mcp/legacy", "", initialize)
		Expect(opened.status).To(Equal(http.StatusOK), opened.body)
		Expect(opened.get("result.capabilities.tools.listChanged")).To(Equal("true"))

		session := opened.header.Get("Mcp-Session-Id")
		Expect(session).NotTo(BeEmpty())

		for range 6 {
			marker := unique("session")
			called := olderMCP(eva, "/mcp/legacy", session, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"echo","arguments":{"text":"`+marker+`"}}}`)
			Expect(called.status).To(Equal(http.StatusOK), called.body)
			Expect(said(called)).To(ContainSubstring(marker))
		}

		// The session is this person's and this server's.
		Expect(olderMCP(token(unique("other"), "engineering"), "/mcp/legacy", session, `{"jsonrpc":"2.0","id":5,"method":"tools/list"}`).status).To(Equal(http.StatusNotFound))
		Expect(olderMCP(eva, "/mcp/older", session, `{"jsonrpc":"2.0","id":5,"method":"tools/list"}`).status).To(Equal(http.StatusNotFound))
	})

	It("has the tools of every server at one address", func() {
		listed := modernMCP(eva, "/mcp", "tools/list", "")
		Expect(listed.status).To(Equal(http.StatusOK), listed.body)
		Expect(names(listed)).To(ContainElements("legacy_echo", "older_echo", "signed_echo", "exchanged_whoami"))

		for range 6 {
			Expect(modernMCP(eva, "/mcp", "tools/list", "").body).To(Equal(listed.body), "the list is the same bytes on every replica")
		}

		marker := unique("combined")
		Expect(said(echo(eva, "/mcp", "older_echo", marker))).To(ContainSubstring(marker))

		none := echo(eva, "/mcp", "nothing_echo", "x")
		Expect(none.status).To(Equal(http.StatusOK))
		Expect(none.get("result.isError")).To(Equal("true"), "a tool of no server is an error the model reads: "+none.body)
	})

	It("finds tools by words in the search mode", func() {
		listed := modernMCP(eva, "/mcp?tools=search", "tools/list", "")
		Expect(names(listed)).To(Equal([]string{"search_tools", "call_tool"}), listed.body)

		found := modernMCP(eva, "/mcp?tools=search", "tools/call", `"name":"search_tools","arguments":{"query":"echo text"},`)
		Expect(found.status).To(Equal(http.StatusOK), found.body)

		first := gjson.Get(found.body, "result.structuredContent.tools.#.name").String()
		Expect(first).To(ContainSubstring("legacy_echo"))
		Expect(found.get("result.structuredContent.tools.0.inputSchema.type")).To(Equal("object"))

		for range 6 {
			again := modernMCP(eva, "/mcp?tools=search", "tools/call", `"name":"search_tools","arguments":{"query":"echo text"},`)
			Expect(gjson.Get(again.body, "result.structuredContent.tools.#.name").String()).To(Equal(first), "the order is the same on every replica")
		}

		marker := unique("search")
		called := modernMCP(eva, "/mcp?tools=search", "tools/call", `"name":"call_tool","arguments":{"name":"legacy_echo","arguments":{"text":"`+marker+`"}},`)
		Expect(said(called)).To(ContainSubstring(marker), called.body)

		Expect(modernMCP(eva, "/mcp?tools=serach", "tools/list", "").status).To(Equal(http.StatusBadRequest), "a misspelled mode must not show every tool")
	})

	It("tells a server who calls, with a token it signs or one it exchanges", func() {
		// A replica that another test restarted publishes its new key a moment after it answers again.
		var keys answer
		Eventually(func() int64 {
			keys = call(http.MethodGet, gatewayURL+"/.well-known/jwks.json", "", "", nil)
			return gjson.Get(keys.body, "keys.#").Int()
		}, 30*time.Second, 500*time.Millisecond).Should(BeNumerically(">=", 3), "every replica publishes a key")
		Expect(keys.status).To(Equal(http.StatusOK))
		Expect(keys.body).NotTo(ContainSubstring(`"d":`), "no private half")

		for range 6 {
			seen := said(modernMCP(eva, "/mcp/signed", "tools/call", `"name":"whoami","arguments":{},`))
			Expect(seen).To(ContainSubstring("Bearer "), "the mock accepted a token of the replica that answered")

			_, signed, _ := strings.Cut(seen, "Bearer ")
			parts := strings.Split(strings.Trim(strings.Fields(signed)[0], `"`), ".")
			Expect(parts).To(HaveLen(3))

			claims, decodeErr := base64.RawURLEncoding.DecodeString(parts[1])
			Expect(decodeErr).NotTo(HaveOccurred())
			Expect(gjson.GetBytes(claims, "sub").String()).To(HavePrefix("mock:e2e-mcp-"))
			Expect(gjson.GetBytes(claims, "aud").String()).To(Equal("mock-signed"))
			Expect(gjson.GetBytes(claims, "exp").Int() - gjson.GetBytes(claims, "iat").Int()).To(BeEquivalentTo(300))
			Expect(gjson.GetBytes(claims, "groups").String()).To(ContainSubstring("oncall"))
		}

		ben := unique("ben")

		mine := said(modernMCP(eva, "/mcp/exchanged", "tools/call", `"name":"whoami","arguments":{},`))
		theirs := said(modernMCP(token(ben, "engineering"), "/mcp/exchanged", "tools/call", `"name":"whoami","arguments":{},`))

		Expect(mine).To(ContainSubstring("Bearer exchanged.mock-exchanged.e2e-mcp-"))
		Expect(theirs).To(ContainSubstring("Bearer exchanged.mock-exchanged." + ben + "."))
	})

	It("writes down who called what", func() {
		marker := unique("logged")
		Expect(said(modernMCP(eva, "/mcp?tools=search", "tools/call", `"name":"call_tool","arguments":{"name":"older_echo","arguments":{"text":"`+marker+`"}},`))).To(ContainSubstring(marker))

		// The log is written in batches, by the worker.
		Eventually(func() string {
			return call(http.MethodGet, adminURL+"/api/v1/mcp/calls?limit=20", eva, "", nil).body
		}).Should(And(ContainSubstring(`"server":"older"`), ContainSubstring(`"tool":"echo"`), Not(ContainSubstring(marker)), Not(ContainSubstring(`"tool":"call_tool"`))),
			"the log names the server and the tool, and holds no arguments")
	})

	It("switches a server off for everyone, and tells the clients that wait", Serial, func(ctx SpecContext) {
		root := token("root", "admin")
		header := map[string]string{"X-Aigw-Csrf": "1"}

		// Several streams, so that every replica holds one.
		streams := make([]<-chan string, 0, 8)
		for range 4 {
			streams = append(streams, listening(ctx, eva, "/mcp"), listening(ctx, eva, "/mcp/legacy"))
		}

		for _, stream := range streams {
			var first string
			Eventually(stream).Should(Receive(&first))
			Expect(first).To(And(ContainSubstring("notifications/subscriptions/acknowledged"), ContainSubstring(`"toolsListChanged":true`)))
		}

		DeferCleanup(func() {
			call(http.MethodDelete, adminURL+"/api/v1/mcp/servers/older/disabled", root, "", header)
		})

		off := call(http.MethodPut, adminURL+"/api/v1/mcp/servers/older/disabled", root, `{"reason":"The e2e suite tests the switch."}`, header)
		Expect(off.status).To(Equal(http.StatusOK), off.body)

		// Every replica refuses within seconds, and says why.
		Eventually(func() []int {
			statuses := make([]int, 0, 6)
			for range 6 {
				statuses = append(statuses, echo(eva, "/mcp/older", "echo", "x").status)
			}

			return statuses
		}).Should(HaveEach(http.StatusServiceUnavailable))
		Expect(echo(eva, "/mcp/older", "echo", "x").body).To(ContainSubstring("The e2e suite tests the switch."))
		Expect(names(modernMCP(eva, "/mcp", "tools/list", ""))).NotTo(ContainElement("older_echo"))

		// The ones at the combined address hear that their tools changed.
		// The ones at another server hear it too: a switch may be any.
		for _, stream := range streams {
			var notice string
			Eventually(stream).Should(Receive(&notice))
			Expect(notice).To(And(ContainSubstring("notifications/tools/list_changed"), ContainSubstring(`"io.modelcontextprotocol/subscriptionId":9`)))
		}

		on := call(http.MethodDelete, adminURL+"/api/v1/mcp/servers/older/disabled", root, "", header)
		Expect(on.status).To(Equal(http.StatusOK), on.body)

		Eventually(func() []int {
			statuses := make([]int, 0, 6)
			for range 6 {
				statuses = append(statuses, echo(eva, "/mcp/older", "echo", "x").status)
			}

			return statuses
		}).Should(HaveEach(http.StatusOK))
	})
})
