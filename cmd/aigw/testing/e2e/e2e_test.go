//go:build e2e

// Package e2e runs against the local stack: `mise run dev:up` first. It
// kills and scales containers of that stack, and resets the mock.
package e2e_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/redis/go-redis/v9"
)

const (
	gatewayURL = "http://localhost:8080"
	adminURL   = "http://localhost:8082"
	mockURL    = "http://localhost:9000"
	redisAddr  = "localhost:6380"
	compose    = "../../../../deploy/compose.yaml"

	// A stream of 100 pieces with 100 new and 1,000 cached tokens of input,
	// at the prices of Claude Sonnet 5.5.
	streamCost = 100*2 + 1000/10 + 200*10
)

func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	EnforceDefaultTimeoutsWhenUsingContexts()
	SetDefaultEventuallyTimeout(20 * time.Second)
	SetDefaultEventuallyPollingInterval(100 * time.Millisecond)
	RunSpecs(t, "local stack")
}

// The suite sends hundreds of requests, and a stack with a key of a real
// provider would send some of them there and be billed. So it looks at the
// replicas that are running, and not at the shell: a stack that failed to
// start again still has the settings of its last start.
var _ = BeforeSuite(func(ctx SpecContext) {
	for _, replica := range replicas(ctx) {
		environment := docker(ctx, "inspect", "--format", "{{range .Config.Env}}{{println .}}{{end}}", replica)

		for line := range strings.SplitSeq(environment, "\n") {
			name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
			if (name == "ANTHROPIC_API_KEY" || name == "AI_GATEWAY_API_KEY") && value != "" {
				// The value is never printed.
				Fail("The local stack runs with " + name + ", so this suite would send billed requests to a real provider. " +
					"Start it without the keys, as docs/guides/develop/local-stack.md says, until `mise run dev:up` ends with MOCK ONLY.")
			}
		}
	}
})

func docker(ctx context.Context, arguments ...string) string {
	GinkgoHelper()

	command := exec.CommandContext(ctx, "docker", arguments...)
	command.Env = withoutKeys()

	output, runErr := command.CombinedOutput()
	Expect(runErr).NotTo(HaveOccurred(), string(output))

	return strings.TrimSpace(string(output))
}

// withoutKeys is the environment for every docker command of the suite. Some
// specs create containers, and compose would give those the keys of
// deploy/.env although the stack was started without them. An empty variable
// wins over that file.
func withoutKeys() []string {
	return append(os.Environ(), "ANTHROPIC_API_KEY=", "AI_GATEWAY_API_KEY=")
}

func scale(ctx context.Context, replicas int) {
	GinkgoHelper()
	docker(ctx, "compose", "-f", compose, "up", "-d", "--no-build", "--no-recreate", "--scale", fmt.Sprintf("serve=%d", replicas), "serve")
}

func replicas(ctx context.Context) []string {
	GinkgoHelper()

	return strings.Fields(docker(ctx, "compose", "-f", compose, "ps", "-q", "serve"))
}

func control(method, path, body string) string {
	GinkgoHelper()

	request, requestErr := http.NewRequest(method, mockURL+path, strings.NewReader(body))
	Expect(requestErr).NotTo(HaveOccurred())

	response, sendErr := http.DefaultClient.Do(request)
	Expect(sendErr).NotTo(HaveOccurred())

	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(response.Body)
	Expect(readErr).NotTo(HaveOccurred())

	return string(content)
}

func token(user, groups string) string {
	GinkgoHelper()

	return control(http.MethodGet, "/token?user="+user+"&groups="+groups, "")
}

// send returns the status and the body, also when the stream broke off.
func send(bearer, body string) (int, string, error) {
	request, requestErr := http.NewRequest(http.MethodPost, gatewayURL+"/v1/messages", strings.NewReader(body))
	if requestErr != nil {
		return 0, "", requestErr
	}

	request.Header.Set("Authorization", "Bearer "+bearer)

	response, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		return 0, "", sendErr
	}
	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(bufio.NewReader(response.Body))

	return response.StatusCode, string(content), readErr
}

func prompt(model, more string) string {
	return fmt.Sprintf(`{"model":%q,"max_tokens":10%s,"messages":[{"role":"user","content":"hi"}]}`, model, more)
}

// load opens streams for many users and counts how they end.
type load struct {
	group            sync.WaitGroup
	mutex            sync.Mutex
	complete, broken int
	problems         []string
}

func (load *load) stream(bearer string) {
	load.group.Go(func() {
		status, body, sendErr := send(bearer, prompt("claude-sonnet-5-5", `,"stream":true`))

		load.mutex.Lock()
		defer load.mutex.Unlock()

		if status == http.StatusOK && strings.Contains(body, "message_stop") {
			load.complete++

			return
		}

		load.broken++
		load.problems = append(load.problems, fmt.Sprintf("%d %v", status, sendErr))
	})
}

var _ = Describe("the gateway", Ordered, func() {
	var store *redis.Client

	BeforeAll(func() {
		store = redis.NewClient(&redis.Options{Addr: redisAddr})
		DeferCleanup(store.Close)
	})

	BeforeEach(func() {
		control(http.MethodPost, "/control/reset", "")
		DeferCleanup(func() { control(http.MethodPost, "/control/reset", "") })
	})

	users := func(count int) []string {
		run := time.Now().UnixNano()
		names := make([]string, count)
		for index := range names {
			names[index] = fmt.Sprintf("e2e-%d-%d", run, index)
		}

		return names
	}

	spend := func(_ context.Context, names []string) int64 {
		total := int64(0)
		for _, name := range names {
			total += spentBy(name)
		}

		return total
	}

	inFlight := func(ctx context.Context, names []string) int64 {
		total := int64(0)
		for _, name := range names {
			value, _ := store.Get(ctx, "aigw:concurrent:mock:"+name).Int64()
			total += value
		}

		return total
	}

	It("streams, charges and keeps the user's token to itself", func(ctx SpecContext) {
		name := users(1)
		control(http.MethodPut, "/control/behavior", `{"chunks":100,"chunkDelayMillis":1}`)

		status, body, sendErr := send(token(name[0], ""), prompt("claude-sonnet-5-5", `,"stream":true`))
		Expect(sendErr).NotTo(HaveOccurred())
		Expect(status).To(Equal(http.StatusOK))
		Expect(body).To(ContainSubstring("message_stop"))
		Eventually(spend).WithContext(ctx).WithArguments(name).Should(BeEquivalentTo(streamCost))

		received := control(http.MethodGet, "/control/requests", "")
		Expect(received).To(ContainSubstring(`"apiKey":"mock"`))
		Expect(received).NotTo(ContainSubstring("Authorization"))
	})

	It("sends no Fable request anywhere once the proof is gone", func() {
		bearer := token("eva", "engineering")

		Eventually(func() int {
			status, _, _ := send(bearer, prompt("claude-fable-5-2", ""))

			return status
		}, "15s", "200ms").Should(Equal(http.StatusOK))

		control(http.MethodPut, "/control/retention", `{"level":"standard"}`)

		Eventually(func() int {
			status, _, _ := send(bearer, prompt("claude-fable-5-2", ""))

			return status
		}, "15s", "200ms").Should(Equal(http.StatusForbidden))

		// Every replica has to know by now.
		time.Sleep(5 * time.Second)

		before := control(http.MethodGet, "/control/requests", "")

		for _, body := range []string{
			prompt("claude-fable-5-2", ""),
			prompt("claude-fable-5-2", `,"stream":true`),
			prompt("claude-opus-5-5", `,"fallbacks":[{"model":"claude-fable-5-2"}]`),
			prompt("claude-opus-5-5", `,"tools":[{"type":"advisor_20260301","name":"advisor","model":"claude-fable-5-2"}]`),
		} {
			for range 6 {
				status, _, sendErr := send(bearer, body)
				Expect(sendErr).NotTo(HaveOccurred())
				Expect(status).To(Equal(http.StatusForbidden))
			}
		}

		Expect(control(http.MethodGet, "/control/requests", "")).To(Equal(before))
	})

	It("loses no charge and only its own streams when a replica is killed", func(ctx SpecContext) {
		DeferCleanup(func(ctx SpecContext) { scale(ctx, 3) })
		control(http.MethodPut, "/control/behavior", `{"chunks":100,"chunkDelayMillis":60}`)

		names := users(30)
		running := &load{}
		for _, name := range names {
			running.stream(token(name, ""))
		}

		victim := replicas(ctx)[0]
		Eventually(inFlight).WithContext(ctx).WithArguments(names).Should(BeEquivalentTo(len(names)))

		host := docker(ctx, "inspect", "-f", "{{.Config.Hostname}}", victim)
		leases, keysErr := store.Keys(ctx, "aigw:inflight:"+host+"-*").Result()
		Expect(keysErr).NotTo(HaveOccurred())
		Expect(leases).To(HaveLen(1))

		lost, lenErr := store.HLen(ctx, leases[0]).Result()
		Expect(lenErr).NotTo(HaveOccurred())
		Expect(lost).To(BeNumerically(">", 0))

		docker(ctx, "kill", victim)
		killed := time.Now()

		Eventually(func() int64 { return store.Exists(ctx, leases[0]).Val() }, "30s", "100ms").Should(BeZero())
		GinkgoWriter.Printf("%d requests of the killed replica settled after %s\n", lost, time.Since(killed).Round(time.Millisecond))

		running.group.Wait()
		Expect(running.broken).To(BeEquivalentTo(lost), strings.Join(running.problems, "\n"))
		Eventually(inFlight).WithContext(ctx).WithArguments(names).Should(BeZero())

		// The estimate: about 20 tokens of input and 1,000 of output.
		settled := spend(ctx, names)
		Expect(settled - int64(running.complete)*streamCost).To(BeNumerically("~", lost*10_040, lost*20))
	}, SpecTimeout(2*time.Minute))

	It("answers 120 people at the same moment", func(ctx SpecContext) {
		control(http.MethodPut, "/control/behavior", `{"chunks":20,"chunkDelayMillis":10}`)

		names := users(120)
		bearers := make([]string, len(names))
		for index, name := range names {
			bearers[index] = token(name, "")
		}

		running := &load{}
		for _, bearer := range bearers {
			running.stream(bearer)
		}

		running.group.Wait()

		Expect(running.broken).To(BeZero(), strings.Join(running.problems, "\n"))
		Expect(running.complete).To(Equal(len(names)))
		Eventually(inFlight).WithContext(ctx).WithArguments(names).Should(BeZero())
	})

	It("breaks no stream when it scales out and in", func(ctx SpecContext) {
		DeferCleanup(func(ctx SpecContext) { scale(ctx, 3) })
		control(http.MethodPut, "/control/behavior", `{"chunks":100,"chunkDelayMillis":30}`)

		names := users(40)
		bearers := make([]string, len(names))
		for index, name := range names {
			bearers[index] = token(name, "")
		}

		running := &load{}
		started := 0
		keep := func(duration time.Duration) {
			for end := time.Now().Add(duration); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
				running.stream(bearers[started%len(bearers)])
				started++
			}
		}

		finished := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(finished)
			scale(ctx, 6)
			time.Sleep(3 * time.Second)
			scale(ctx, 3)
		}()

		for done := false; !done; {
			keep(500 * time.Millisecond)

			select {
			case <-finished:
				done = true
			default:
			}
		}

		keep(2 * time.Second)
		running.group.Wait()
		GinkgoWriter.Printf("%d streams, %d broken\n", started, running.broken)

		Expect(running.broken).To(BeZero(), strings.Join(running.problems, "\n"))
		Eventually(inFlight).WithContext(ctx).WithArguments(names).Should(BeZero())
		Eventually(spend).WithContext(ctx).WithArguments(names).Should(BeEquivalentTo(started * streamCost))
	}, SpecTimeout(4*time.Minute))
})
