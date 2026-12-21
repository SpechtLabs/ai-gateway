// Command loadtest measures what the gateway adds to a request. It sends the
// same requests through the gateway and straight to the mock provider, keeps
// the streams open, and compares the times to the first event. The stack has to
// be up: `mise run dev:up`.
//
// It refuses to start against a stack with a key of a real provider, against
// a gateway that stores content unless -keep-content is given, and when the
// Docker disk would be left with less than -min-free. It runs from the root
// of the repository.
//
// It's a Go program and not a k6 script because k6's HTTP client returns a
// response only when it is complete. It can't see the first event of a stream,
// and it would hold every answer in memory.
//
//	main.go    flags, the verdict and the exit code
//	guard.go   what keeps a run from costing money or filling the disk
//	run.go     sends requests at a steady rate
//	stream.go  one request and the times of its stream
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// The exit codes.
const (
	exitOK     = 0
	exitMissed = 1
	exitError  = 2
)

// defaultMinFreeGiB is what the Docker disk keeps free unless -min-free says
// otherwise. A Postgres that runs out of room stops, and so does the stack.
const defaultMinFreeGiB = 10

// maxDirect is the slowest p99 without the gateway that still allows a verdict.
// Above it, the numbers describe the machine and not the gateway.
const maxDirect = 50 * time.Millisecond

// settings are the flags. The defaults are the plan's load estimate.
type settings struct {
	gateway string
	mock    string
	rate    int
	length  time.Duration
	stream  time.Duration
	bodyKiB int
	users   int
	maxP50  time.Duration
	maxP99  time.Duration

	// keepContent allows a run against a gateway that stores content.
	keepContent bool

	// minFreeGiB is the free space the Docker disk must keep.
	minFreeGiB int
}

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	chosen := settings{}
	flags := flag.NewFlagSet("loadtest", flag.ContinueOnError)
	flags.StringVar(&chosen.gateway, "gateway", "http://localhost:8080", "address of the gateway")
	flags.StringVar(&chosen.mock, "mock", "http://localhost:9000", "address of the mock provider, which also signs the tokens")
	flags.IntVar(&chosen.rate, "rate", 150, "requests per second through the gateway")
	flags.DurationVar(&chosen.length, "for", time.Minute, "how long to start new requests")
	flags.DurationVar(&chosen.stream, "stream", 10*time.Second, "how long each stream stays open")
	flags.IntVar(&chosen.bodyKiB, "body", 400, "size of a request in KiB")
	flags.IntVar(&chosen.users, "users", 500, "different users, because the gateway limits the streams of each")
	flags.DurationVar(&chosen.maxP50, "max-p50", 5*time.Millisecond, "target for the added time at p50")
	flags.DurationVar(&chosen.maxP99, "max-p99", 15*time.Millisecond, "target for the added time at p99")

	flags.BoolVar(&chosen.keepContent, "keep-content", false, "run although the gateway stores the content of every request, which fills the disk")
	flags.IntVar(&chosen.minFreeGiB, "min-free", defaultMinFreeGiB, "GiB the Docker disk must keep free; the run doesn't start or stops early below it")

	if parseErr := flags.Parse(os.Args[1:]); parseErr != nil {
		return exitError
	}

	result, loadErr := load(ctx, os.Stdout, chosen, guard{run: execute, every: diskInterval})
	if loadErr != nil {
		_, _ = fmt.Fprintln(os.Stderr, loadErr.Display())

		return exitError
	}

	if !report(os.Stdout, chosen, result) {
		return exitMissed
	}

	return exitOK
}

// load checks that the run is safe, sets up the mock, runs the test, and
// puts the mock back.
func load(ctx context.Context, out io.Writer, chosen settings, checks guard) (*result, humane.Error) {
	if chosen.rate < directShare || chosen.users < 1 || chosen.bodyKiB < 1 || chosen.stream < chunkPause || chosen.minFreeGiB < 0 {
		return nil, humane.New("The flags describe no load.",
			fmt.Sprintf("Use a rate of at least %d, and at least one user, 1 KiB and a stream of %s.", directShare, chunkPause),
			"Use a -min-free of 0 or more.")
	}

	// Before anything is sent or changed.
	if realErr := checks.mockOnly(ctx); realErr != nil {
		return nil, realErr
	}

	runner := newRunner(chosen)

	// Also after Ctrl-C, when ctx has ended.
	defer runner.resetMock(context.WithoutCancel(ctx))

	if prepareErr := runner.prepare(ctx); prepareErr != nil {
		return nil, prepareErr
	}

	if admitErr := runner.admit(ctx, out, checks); admitErr != nil {
		return nil, admitErr
	}

	running, stop := context.WithCancel(ctx)
	defer stop()

	stopped := make(chan humane.Error, 1)

	var watching sync.WaitGroup

	watching.Go(func() {
		runner.watch(running, checks, func(why humane.Error) {
			stopped <- why

			stop()
		})
	})

	measured := runner.run(running)

	stop()
	watching.Wait()

	select {
	case why := <-stopped:
		return nil, why
	default:
		return measured, nil
	}
}

// report prints the numbers and says whether the targets are met.
func report(out io.Writer, chosen settings, measured *result) bool {
	through, direct := measured.gateway, measured.direct

	_, _ = fmt.Fprintf(out, "open streams   %d at most\n", measured.mostOpen)
	_, _ = fmt.Fprintf(out, "through        %d requests, %d failed\n", through.sent(), len(through.failures))
	_, _ = fmt.Fprintf(out, "direct         %d requests, %d failed\n", direct.sent(), len(direct.failures))

	// With streams open for as long as they are, a steady rate needs rate
	// times length connections at first. After that, every request should
	// find one that an earlier stream gave back.
	_, _ = fmt.Fprintf(out, "connections    through: %d new, %d reused; direct: %d new, %d reused\n\n",
		through.sent()-through.reused, through.reused, direct.sent()-direct.reused, direct.reused)

	for _, failure := range measured.reasons() {
		_, _ = fmt.Fprintf(out, "  %s\n", failure)
	}

	if len(through.firstEvents) == 0 || len(direct.firstEvents) == 0 {
		_, _ = fmt.Fprintln(out, "No stream finished, so there is nothing to compare.")

		return false
	}

	passed := true

	_, _ = fmt.Fprintln(out, "first event     direct    through      added     target")

	for _, line := range []struct {
		name    string
		percent int
		target  time.Duration
	}{{"p50", 50, chosen.maxP50}, {"p99", 99, chosen.maxP99}} {
		before, after := direct.percentile(line.percent), through.percentile(line.percent)
		added := after - before
		verdict := "ok"

		if added > line.target {
			verdict, passed = "missed", false
		}

		_, _ = fmt.Fprintf(out, "%-10s %11s %10s %10s %10s  %s\n", line.name,
			round(before), round(after), round(added), line.target, verdict)
	}

	if slowest := direct.percentile(99); slowest > maxDirect {
		_, _ = fmt.Fprintf(out, "\nEven without the gateway, p99 is %s. This machine is too busy to measure with: lower -rate or -stream.\n", round(slowest))

		return false
	}

	// One request in a thousand may fail.
	if len(through.failures)*1000 > through.sent() {
		_, _ = fmt.Fprintln(out, "\nMore than 0.1% of the requests through the gateway failed.")

		return false
	}

	return passed
}

func round(duration time.Duration) time.Duration {
	return duration.Round(10 * time.Microsecond)
}
