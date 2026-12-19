//go:build e2e

package e2e_test

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	. "github.com/onsi/gomega"
	"github.com/tidwall/gjson"
)

// answer is what a server sent.
type answer struct {
	status int
	header http.Header
	body   string
}

// get reads a value from a JSON body.
func (answer answer) get(path string) string { return gjson.Get(answer.body, path).String() }

var client = &http.Client{Timeout: 2 * time.Minute}

func call(method, address, bearer, body string, header map[string]string) answer {
	request, requestErr := http.NewRequest(method, address, strings.NewReader(body))
	ExpectWithOffset(1, requestErr).NotTo(HaveOccurred())

	request.Header.Set("Authorization", "Bearer "+bearer)
	request.Header.Set("Content-Type", "application/json")

	for name, value := range header {
		request.Header.Set(name, value)
	}

	response, sendErr := client.Do(request)
	ExpectWithOffset(1, sendErr).NotTo(HaveOccurred())

	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(response.Body)
	ExpectWithOffset(1, readErr).NotTo(HaveOccurred())

	return answer{status: response.StatusCode, header: response.Header, body: string(content)}
}

// ask sends a request to the gateway.
func ask(bearer, path, body string) answer {
	return call(http.MethodPost, gatewayURL+path, bearer, body, nil)
}

// admin calls the admin API as an admin.
func admin(method, path, body string) answer {
	return call(method, adminURL+"/api/v1"+path, token("root", "admin"), body, nil)
}

// mine calls the admin API as a user.
func mine(user, path string) answer {
	return call(http.MethodGet, adminURL+"/api/v1"+path, token(user, ""), "", nil)
}

// spentBy returns what a user spent in this week, from the shared state.
func spentBy(user string) int64 {
	return gjson.Get(mine(user, "/budgets/me").body, `items.#(name=="weekly").spentMicros`).Int()
}

// unique returns a user nobody used before.
func unique(name string) string { return fmt.Sprintf("e2e-%s-%d", name, time.Now().UnixNano()) }

// received returns the calls a fake provider got, each with whether its body
// contained the marker.
func received(provider, marker string) []gjson.Result {
	return gjson.Parse(control(http.MethodGet, "/"+provider+"/control/requests?contains="+url.QueryEscape(marker), "")).Array()
}

// reached counts the calls that contained the marker.
func reached(provider, marker string) int {
	count := 0
	for _, call := range received(provider, marker) {
		if call.Get("contains").Bool() {
			count++
		}
	}

	return count
}

func behave(provider, behavior string) {
	control(http.MethodPut, "/"+provider+"/control/behavior", behavior)
}

// mineSum adds up a field of a user's usage.
func mineSum(user, field string) int64 {
	total := int64(0)
	for _, value := range gjson.Get(mine(user, "/usage/summary").body, "items.#."+field).Array() {
		total += value.Int()
	}

	return total
}
