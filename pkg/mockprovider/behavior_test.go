package mockprovider_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	messagesBody  = `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`
	responsesBody = `{"model":"m","input":[{"role":"user","content":"hi"}]}`
)

func streaming(body string) string { return strings.Replace(body, `{`, `{"stream":true,`, 1) }

func TestForcedStatus(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, path, body string
		status           string
		want             int
		text             string
	}{
		{name: "messages 429", path: "/v1/messages", body: messagesBody, status: "429", want: 429, text: "rate_limit_error"},
		{name: "messages 529", path: "/v1/messages", body: messagesBody, status: "529", want: 529, text: "overloaded_error"},
		{name: "messages 401", path: "/v1/messages", body: messagesBody, status: "401", want: 401, text: "authentication_error"},
		{name: "responses 429", path: "/v1/responses", body: responsesBody, status: "429", want: 429, text: "rate_limit_exceeded"},
		{name: "chat 500", path: "/v1/chat/completions", body: messagesBody, status: "500", want: 500, text: "server_error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			world := start(t)
			world.put("/a/control/behavior", `{"chunkDelayMillis":0,"count":2,"retryAfterSeconds":7,"status":`+tc.status+`}`)

			for range 2 {
				refused := world.post("/a"+tc.path, tc.body)
				world.expect(refused, tc.want, tc.text)

				if after := refused.header.Get("Retry-After"); (after == "7") != (tc.want == http.StatusTooManyRequests) {
					t.Errorf("Retry-After %q", after)
				}
			}

			world.expect(world.post("/a"+tc.path, tc.body), http.StatusOK, "answer")
			world.expect(world.post("/b"+tc.path, tc.body), http.StatusOK, "answer")
		})
	}
}

func TestFaultsInAStream(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, path, body, want, never string }{
		{name: "messages", path: "/a/v1/messages", body: messagesBody, want: "event: error", never: "message_stop"},
		{name: "responses", path: "/a/v1/responses", body: responsesBody, want: "response.failed", never: "response.completed"},
		{name: "chat", path: "/a/v1/chat/completions", body: messagesBody, want: `"error":{`, never: "[DONE]"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			world := start(t)

			world.put("/a/control/behavior", `{"chunkDelayMillis":0,"count":1,"fault":"error"}`)

			failed := world.post(tc.path, streaming(tc.body))
			world.expect(failed, http.StatusOK, tc.want)

			if strings.Contains(failed.body, tc.never) {
				t.Errorf("the stream ended normally: %s", failed.body)
			}

			// A short answer fails too.
			world.put("/a/control/behavior", `{"chunkDelayMillis":0,"count":1,"fault":"break"}`)

			broken := world.post(tc.path, streaming(strings.Replace(tc.body, "hi", "[[say:x]]", 1)))
			if broken.err == nil || broken.status != http.StatusOK || broken.body == "" {
				t.Errorf("the stream didn't break: %d %q", broken.status, broken.body)
			}

			world.expect(world.post(tc.path, streaming(tc.body)), http.StatusOK, tc.never)
		})
	}
}

func TestHang(t *testing.T) {
	t.Parallel()

	world := start(t)
	world.put("/a/control/behavior", `{"fault":"hang","count":1}`)

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, world.address+"/a/v1/messages", strings.NewReader(messagesBody))
	if requestErr != nil {
		t.Fatal(requestErr)
	}

	response, sendErr := http.DefaultClient.Do(request)
	if sendErr == nil {
		_ = response.Body.Close()

		t.Error("the mock answered")
	}

	world.expect(world.post("/a/v1/messages", messagesBody), http.StatusOK, "answer")
}

func TestBehaviorIsChecked(t *testing.T) {
	t.Parallel()

	world := start(t)
	for _, body := range []string{`{"fault":"typo"}`, `{"statuss":1}`, `{"status":200}`, `{"encryptedError":"x"}`} {
		world.expect(world.send(http.MethodPut, "/a/control/behavior", body), http.StatusBadRequest, "")
	}
}

func TestQuota(t *testing.T) {
	t.Parallel()

	world := start(t)
	world.put("/a/control/behavior", `{"chunkDelayMillis":0,"fixedUsage":true,"chunks":10}`)
	world.put("/a/control/quota", `{"tokensPerMinute":1200,"outputWeight":10}`)

	used := func(want int64) {
		t.Helper()

		// The stream's last byte can arrive before the call is settled.
		for range 100 {
			if world.send(http.MethodGet, "/a/control/quota", "").json("used").Int() == want {
				return
			}

			time.Sleep(10 * time.Millisecond)
		}

		t.Fatalf("used %s, want %d", world.send(http.MethodGet, "/a/control/quota", "").body, want)
	}

	call := func(maxOutput string) answer {
		return world.post("/a/v1/messages", strings.Replace(messagesBody, `"max_tokens":10`, `"max_tokens":`+maxOutput, 1))
	}

	// 100 new input and the maximum have to fit. Cached input is free.
	world.expect(call("1101"), http.StatusTooManyRequests, "Too many tokens")
	used(0)
	world.expect(call("1100"), http.StatusOK, "")

	// Corrected to 100 input and 20 output times 10.
	used(300)
	world.clock.advance(30 * time.Second)
	world.expect(call("800"), http.StatusOK, "")
	used(600)
	world.expect(call("501"), http.StatusTooManyRequests, "")

	// The first call leaves the window, the second one stays.
	world.clock.advance(30 * time.Second)
	used(300)
	world.expect(call("501"), http.StatusOK, "")
}
