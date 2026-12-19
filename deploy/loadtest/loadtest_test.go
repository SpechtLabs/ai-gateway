package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
)

// The mock stands in for the gateway too: it serves the same API.
func TestLoad(t *testing.T) {
	mock, mockErr := mockprovider.New("http://localhost")
	if mockErr != nil {
		t.Fatal(mockErr)
	}

	server := httptest.NewServer(mock.Handler())
	defer server.Close()

	measured, loadErr := load(t.Context(), settings{
		gateway: server.URL, mock: server.URL, rate: 50, length: 300 * time.Millisecond,
		stream: 200 * time.Millisecond, bodyKiB: 20, users: 3,
	})
	if loadErr != nil {
		t.Fatal(loadErr)
	}

	if len(measured.gateway.firstEvents) < 5 || len(measured.direct.firstEvents) < 1 || len(measured.reasons()) != 0 {
		t.Errorf("got %d through, %d direct, failures %v",
			len(measured.gateway.firstEvents), len(measured.direct.firstEvents), measured.reasons())
	}

	if measured.mostOpen < 5 {
		t.Errorf("at most %d streams were open, so they didn't overlap", measured.mostOpen)
	}
}

func TestReport(t *testing.T) {
	times := func(milliseconds ...int) side {
		measured := side{}
		for _, value := range milliseconds {
			measured.firstEvents = append(measured.firstEvents, time.Duration(value)*time.Millisecond)
		}

		return measured
	}
	failing := times(1)
	failing.failures = []string{"status 503"}

	cases := []struct {
		name    string
		gateway side
		direct  side
		want    bool
		says    string
	}{
		{"within the targets", times(3, 3, 3), times(1, 1, 1), true, "ok"},
		{"too slow", times(9, 9, 9), times(1, 1, 1), false, "missed"},
		{"failures", failing, times(1, 1, 1), false, "More than 0.1%"},
		{"nothing measured", side{}, times(1, 1, 1), false, "nothing to compare"},
		{"busy machine", times(60, 60, 60), times(60, 60, 60), false, "too busy"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer

			got := report(&out, settings{maxP50: 5 * time.Millisecond, maxP99: 15 * time.Millisecond},
				&result{gateway: tc.gateway, direct: tc.direct})

			if got != tc.want || !strings.Contains(out.String(), tc.says) {
				t.Errorf("got %v, want %v with %q in:\n%s", got, tc.want, tc.says, out.String())
			}
		})
	}
}

func TestConversationIsValidJSON(t *testing.T) {
	body := append(conversation(400*1024), `{"role":"user","content":"x"}]}`...)

	if !json.Valid(body) {
		t.Error("the request isn't valid JSON")
	}

	if size := len(body); size < 390*1024 || size > 410*1024 {
		t.Errorf("the request has %d bytes, not about 400 KiB", size)
	}
}
