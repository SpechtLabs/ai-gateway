package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
)

// stack is the mock provider, which stands in for the gateway too, with the
// one page of the usage API the load test asks.
type stack struct {
	*httptest.Server

	// inference counts the requests that would be stored.
	inference atomic.Int64
}

// newStack answers `/api/v1/me` with me, or with status 500 if me is empty.
func newStack(t *testing.T, me string) *stack {
	t.Helper()

	mock, mockErr := mockprovider.New("http://localhost")
	if mockErr != nil {
		t.Fatal(mockErr)
	}

	running := &stack{}
	provider := mock.Handler()

	running.Server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/api/v1/me" && me == "":
			writer.WriteHeader(http.StatusInternalServerError)
		case request.URL.Path == "/api/v1/me":
			_, _ = writer.Write([]byte(me))
		default:
			if request.URL.Path == "/v1/messages" {
				running.inference.Add(1)
			}

			provider.ServeHTTP(writer, request)
		}
	}))
	t.Cleanup(running.Close)

	return running
}

// docker answers like the two programs the guard runs.
type docker struct {
	// real makes the check for keys of real providers fail.
	real bool

	// free is the fourth column of `df -Pk`, in KiB. An empty one makes the
	// command fail.
	free string

	// later, if set, is what is free from the second question on.
	later string

	asked *atomic.Int64
}

func (fake docker) run(_ context.Context, name string, _ ...string) ([]byte, error) {
	if name == providersCheck {
		if fake.real {
			return []byte("REAL PROVIDERS: requests to anthropic are billed. Claude models go there before the mock.\n"), errors.New("exit status 1")
		}

		return []byte("MOCK ONLY: no real provider has a key, so no request is billed.\n"), nil
	}

	free := fake.free
	if fake.asked != nil && fake.asked.Add(1) > 1 && fake.later != "" {
		free = fake.later
	}

	if free == "" {
		return []byte("service \"postgres\" is not running\n"), errors.New("exit status 1")
	}

	return []byte("Filesystem           1024-blocks      Used Available Capacity Mounted on\n" +
		"/dev/vda1             61202244  53000000 " + free + "  94% /var/lib/postgresql\n"), nil
}

const (
	keeps   = `{"subject":"load-0","role":"user","contentStorage":{"retentionHours":72,"readers":1}}`
	forgets = `{"subject":"load-0","role":"user"}`

	// In KiB, as df prints it.
	roomy = "52428800" // 50 GiB
	tight = "1048576"  // 1 GiB
)

func TestLoadIsRefused(t *testing.T) {
	// 20 requests of 1 MiB: 40 MiB of content at most.
	small := settings{rate: 10, length: 2 * time.Second, stream: 200 * time.Millisecond, bodyKiB: 1024, users: 2}

	cases := []struct {
		name   string
		me     string
		change func(*settings)
		docker docker
		says   []string
	}{
		{name: "a stack with a key of a real provider", me: forgets, docker: docker{real: true, free: roomy},
			says: []string{"without keys of real providers", "REAL PROVIDERS"}},
		{name: "a key, and stored content is allowed", me: keeps, change: func(chosen *settings) { chosen.keepContent = true },
			docker: docker{real: true, free: roomy}, says: []string{"without keys of real providers"}},
		{name: "a gateway that stores content", me: keeps, docker: docker{free: roomy},
			says: []string{"stores the content of every request", "up to 40 MiB", "-keep-content"}},
		{name: "a gateway that doesn't say", me: "", docker: docker{free: roomy},
			says: []string{"status 500"}},
		{name: "stored content that doesn't fit", me: keeps,
			change: func(chosen *settings) { chosen.keepContent, chosen.minFreeGiB, chosen.bodyKiB = true, 1, 100*1024 },
			docker: docker{free: "4194304"}, says: []string{"4.0 GiB free", "up to 3.9 GiB", "1.0 GiB of -min-free"}},
		{name: "a gateway that doesn't say, counted as one that stores", me: "",
			change: func(chosen *settings) { chosen.keepContent, chosen.minFreeGiB, chosen.bodyKiB = true, 1, 100*1024 },
			docker: docker{free: "4194304"}, says: []string{"up to 3.9 GiB"}},
		{name: "a disk below the floor without any content", me: forgets, change: func(chosen *settings) { chosen.minFreeGiB = 10 },
			docker: docker{free: tight}, says: []string{"1.0 GiB free", "10.0 GiB of -min-free"}},
		{name: "a disk nobody can read", me: forgets, docker: docker{}, says: []string{"how much room the Docker disk has left"}},
		{name: "a floor below zero", me: forgets, change: func(chosen *settings) { chosen.minFreeGiB = -1 },
			docker: docker{free: roomy}, says: []string{"-min-free of 0 or more"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			running := newStack(t, tc.me)
			chosen := small
			chosen.gateway, chosen.mock = running.URL, running.URL

			if tc.change != nil {
				tc.change(&chosen)
			}

			_, loadErr := load(t.Context(), &bytes.Buffer{}, chosen, guard{run: tc.docker.run, every: time.Hour})
			if loadErr == nil {
				t.Fatal("the run started")
			}

			for _, want := range tc.says {
				if !strings.Contains(loadErr.Display(), want) {
					t.Errorf("the refusal doesn't say %q:\n%s", want, loadErr.Display())
				}
			}

			if sent := running.inference.Load(); sent != 0 {
				t.Errorf("%d requests were sent before the refusal", sent)
			}
		})
	}
}

func TestLoadSaysWhatItWrites(t *testing.T) {
	small := settings{rate: 20, length: time.Second, stream: 200 * time.Millisecond, bodyKiB: 512, users: 2, minFreeGiB: 10}

	cases := []struct {
		name        string
		me          string
		keepContent bool
		says        []string
	}{
		{name: "nothing is stored", me: forgets,
			says: []string{"requests       20 through the gateway, 512 KiB each", "writes         no content", "docker disk    50.0 GiB free, and the run stops below 10.0 GiB"}},
		{name: "nothing is stored, and storing would be allowed", me: forgets, keepContent: true,
			says: []string{"writes         no content"}},
		{name: "content is stored and allowed", me: keeps, keepContent: true,
			says: []string{"writes         up to 20 MiB of stored content (2 copies of each request, before compression)"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			running := newStack(t, tc.me)
			chosen := small
			chosen.gateway, chosen.mock, chosen.keepContent = running.URL, running.URL, tc.keepContent

			var out bytes.Buffer

			measured, loadErr := load(t.Context(), &out, chosen, guard{run: docker{free: roomy}.run, every: time.Hour})
			if loadErr != nil {
				t.Fatal(loadErr.Display())
			}

			if len(measured.gateway.firstEvents) == 0 {
				t.Error("no request went through")
			}

			for _, want := range tc.says {
				if !strings.Contains(out.String(), want) {
					t.Errorf("the output doesn't say %q:\n%s", want, out.String())
				}
			}
		})
	}
}

// The disk has room at the start and too little a moment later.
func TestLoadStopsWhenTheDiskFills(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		later string
		says  string
	}{
		{name: "less than the floor is left", later: tight, says: "stopped early: the Docker disk has 1.0 GiB free, less than the 10.0 GiB of -min-free"},
		{name: "the database's container is gone", later: "gone", says: "is \"gone\", which is no number"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			running := newStack(t, forgets)
			chosen := settings{
				gateway: running.URL, mock: running.URL, rate: 20, length: time.Minute,
				stream: 200 * time.Millisecond, bodyKiB: 20, users: 2, minFreeGiB: 10,
			}

			started := time.Now()

			_, loadErr := load(t.Context(), &bytes.Buffer{}, chosen,
				guard{run: docker{free: roomy, later: tc.later, asked: &atomic.Int64{}}.run, every: 100 * time.Millisecond})
			if loadErr == nil {
				t.Fatal("the run went on")
			}

			if !strings.Contains(loadErr.Display(), tc.says) {
				t.Errorf("the reason doesn't say %q:\n%s", tc.says, loadErr.Display())
			}

			if took := time.Since(started); took > 10*time.Second {
				t.Errorf("the run stopped after %s, not early", took)
			}
		})
	}
}

func TestFree(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		output  string
		fails   bool
		want    int64
		wantErr string
	}{
		{name: "the answer of df", output: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 61202244 53000000 3145728 94% /var/lib/postgresql\n", want: 3 * gibibyte},
		{name: "a full disk", output: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 61202244 61202244 0 100% /var/lib/postgresql\n", want: 0},
		{name: "only the heading", output: "Filesystem 1024-blocks Used Available Capacity Mounted on\n", wantErr: "no free space in it"},
		{name: "nothing", output: "", wantErr: "no free space in it"},
		{name: "a line that is too short", output: "Filesystem 1024-blocks\n/dev/vda1 61202244\n", wantErr: "no free space in it"},
		{name: "no number", output: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 61202244 53000000 - 94% /data\n", wantErr: "no number"},
		{name: "a negative number", output: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/vda1 61202244 53000000 -5 94% /data\n", wantErr: "no number"},
		{name: "docker fails", output: "no such service", fails: true, wantErr: "how much room"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			checks := guard{run: func(context.Context, string, ...string) ([]byte, error) {
				if tc.fails {
					return []byte(tc.output), errors.New("exit status 1")
				}

				return []byte(tc.output), nil
			}}

			got, freeErr := checks.free(t.Context())

			switch {
			case tc.wantErr == "" && freeErr != nil:
				t.Fatal(freeErr.Display())
			case tc.wantErr != "" && (freeErr == nil || !strings.Contains(freeErr.Display(), tc.wantErr)):
				t.Fatalf("got %v, want an error with %q", freeErr, tc.wantErr)
			case got != tc.want:
				t.Errorf("got %d bytes, want %d", got, tc.want)
			}
		})
	}
}

// What filled the disk: the defaults against a gateway that stores content.
func TestExpectedAtTheDefaults(t *testing.T) {
	t.Parallel()

	defaults := settings{rate: 150, length: time.Minute, bodyKiB: 400}

	if got, want := expected(defaults, true), int64(9000)*400*1024*2; got != want {
		t.Errorf("a run at the defaults writes up to %d bytes, want %d", got, want)
	}

	if got := size(expected(defaults, true)); got != "6.9 GiB" {
		t.Errorf("that is %s for people, want 6.9 GiB", got)
	}

	if got := expected(defaults, false); got != 0 {
		t.Errorf("without stored content it counts %d bytes, want 0", got)
	}
}
