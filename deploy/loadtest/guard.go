package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

const (
	// providersCheck says whether the stack that runs has a key of a real
	// provider. Like composeFile, it is a path from the root of the
	// repository, where `mise run loadtest` runs.
	providersCheck = "deploy/local/providers.sh"
	composeFile    = "deploy/compose.yaml"

	// dataService is the container whose volume is on the disk that fills,
	// and dataPath is where that volume is.
	dataService = "postgres"
	dataPath    = "/var/lib/postgresql"

	// contentCopies is how many copies of a request body a gateway with
	// `store.content: full` keeps at most: as the program sent it and as the
	// provider got it.
	contentCopies = 2

	// diskInterval is how often a run looks at the disk.
	diskInterval = 5 * time.Second

	gibibyte = int64(1) << 30
)

// command runs a program and returns what it printed.
type command func(ctx context.Context, name string, arguments ...string) ([]byte, error)

func execute(ctx context.Context, name string, arguments ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, arguments...).CombinedOutput() //nolint:gosec // G204: the two callers pass constants of this package, never input.
}

// guard is what keeps a run from costing money or filling the disk.
type guard struct {
	run command

	// every is how often a run looks at the disk.
	every time.Duration
}

// mockOnly fails unless every running container of the stack is without a
// key of a real provider. There is no flag to get past it: the model of the
// load goes to a real provider first where one has a key.
func (guard guard) mockOnly(ctx context.Context) humane.Error {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()

	output, runErr := guard.run(ctx, providersCheck, "--mock-only")
	if runErr != nil {
		return humane.New("The load test only runs against a stack without keys of real providers, and this one has a key or can't be read.",
			strings.TrimSpace(string(output)),
			"Run it from the root of the repository, after `mise run dev:up` ended with MOCK ONLY.")
	}

	return nil
}

// free returns the bytes left on the disk that holds the stack's data. It
// asks inside the database's container, because with Docker Desktop that
// disk belongs to a virtual machine and the host can't see it.
func (guard guard) free(ctx context.Context) (int64, humane.Error) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()

	output, runErr := guard.run(ctx, "docker", "compose", "-f", composeFile, "exec", "-T", dataService, "df", "-Pk", dataPath)
	if runErr != nil {
		return 0, humane.Wrap(runErr, "Nobody could say how much room the Docker disk has left.",
			"Check that the stack is up: `mise run dev:up`.")
	}

	// Filesystem 1024-blocks Used Available Capacity Mounted on
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	fields := strings.Fields(lines[len(lines)-1])

	const available = 3
	if len(lines) < 2 || len(fields) <= available {
		return 0, humane.New("The answer of `df` in the database's container has no free space in it.",
			"Run `docker compose -f "+composeFile+" exec "+dataService+" df -Pk "+dataPath+"` and report what it prints.")
	}

	blocks, parseErr := strconv.ParseInt(fields[available], 10, 64)
	if parseErr != nil || blocks < 0 {
		return 0, humane.New(fmt.Sprintf("The free space in the answer of `df` is %q, which is no number.", fields[available]),
			"Run `docker compose -f "+composeFile+" exec "+dataService+" df -Pk "+dataPath+"` and report what it prints.")
	}

	const blockSize = 1024

	return blocks * blockSize, nil
}

// keepsContent asks the gateway whether it stores prompts and answers.
func (runner *runner) keepsContent(ctx context.Context) (bool, humane.Error) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()

	const advice = "Check that -gateway is the address people use, which also serves `/api/v1/me`."

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, runner.settings.gateway+"/api/v1/me", http.NoBody)
	if requestErr != nil {
		return false, humane.Wrap(requestErr, "The address of the gateway isn't valid.", "Use -gateway http://host:port.")
	}

	request.Header.Set("Authorization", "Bearer "+runner.tokens[0])

	response, sendErr := runner.client.Do(request)
	if sendErr != nil {
		return false, humane.Wrap(sendErr, "The gateway didn't say whether it stores content.", advice)
	}

	defer func() { _ = response.Body.Close() }()

	const most = 1 << 20

	content, readErr := io.ReadAll(io.LimitReader(response.Body, most))
	if readErr != nil || response.StatusCode != http.StatusOK {
		return false, humane.New(fmt.Sprintf("The gateway answered the question whether it stores content with status %d.", response.StatusCode), advice)
	}

	var me v1alpha1.Me
	if decodeErr := json.Unmarshal(content, &me); decodeErr != nil {
		return false, humane.Wrap(decodeErr, "The gateway's answer to the question whether it stores content can't be read.", advice)
	}

	return me.ContentStorage != nil, nil
}

// expected is how many bytes of content a run writes at most, before the
// store compresses them. Without stored content it is 0: usage events and
// telemetry are small next to it and are not counted.
func expected(chosen settings, keeps bool) int64 {
	if !keeps {
		return 0
	}

	const kibibyte = 1024

	return requests(chosen) * int64(chosen.bodyKiB) * kibibyte * contentCopies
}

// requests is how many requests go through the gateway.
func requests(chosen settings) int64 {
	return int64(chosen.rate) * int64(chosen.length/time.Second)
}

// admit decides before the first request whether the run may start, and
// says what it will write.
func (runner *runner) admit(ctx context.Context, out io.Writer, checks guard) humane.Error {
	chosen := runner.settings

	keeps, askErr := runner.keepsContent(ctx)
	if askErr != nil && !chosen.keepContent {
		return askErr
	}

	// Somebody who allowed stored content and got no answer is counted as
	// if the gateway kept it.
	keeps = keeps || askErr != nil

	if keeps && !chosen.keepContent {
		return humane.New(fmt.Sprintf("The gateway stores the content of every request, and this run would write up to %s of it.", size(expected(chosen, true))),
			"Turn `store.content` off in deploy/local/aigw.yaml and run `mise run dev:up` again.",
			"Or pass -keep-content to measure with stored content, with a smaller -rate, -for or -body.")
	}

	writes := expected(chosen, keeps)

	left, freeErr := checks.free(ctx)
	if freeErr != nil {
		return freeErr
	}

	floor := int64(chosen.minFreeGiB) * gibibyte

	_, _ = fmt.Fprintf(out, "requests       %d through the gateway, %d KiB each\n", requests(chosen), chosen.bodyKiB)

	if keeps {
		_, _ = fmt.Fprintf(out, "writes         up to %s of stored content (%d copies of each request, before compression)\n", size(writes), contentCopies)
	} else {
		_, _ = fmt.Fprintln(out, "writes         no content, only usage events and telemetry")
	}

	_, _ = fmt.Fprintf(out, "docker disk    %s free, and the run stops below %s\n\n", size(left), size(floor))

	if left-writes < floor {
		return humane.New(fmt.Sprintf("The Docker disk has %s free. After up to %s of this run, less than the %s of -min-free would be left.", size(left), size(writes), size(floor)),
			"Free space with `docker system prune` or `mise run dev:down`, which deletes the stack's data.",
			"Or lower -rate, -for or -body.")
	}

	return nil
}

// watch looks at the disk while the run goes on, and ends the run when less
// than the floor is left. It returns when ctx ends.
func (runner *runner) watch(ctx context.Context, checks guard, stop func(humane.Error)) {
	ticker := time.NewTicker(checks.every)
	defer ticker.Stop()

	floor := int64(runner.settings.minFreeGiB) * gibibyte

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		left, freeErr := checks.free(ctx)
		if ctx.Err() != nil {
			return
		}

		if freeErr != nil {
			stop(humane.Wrap(freeErr, "The run stopped, because nobody could say any more how much room the Docker disk has.",
				"Check the stack with `docker compose -f "+composeFile+" ps`."))

			return
		}

		if left < floor {
			stop(humane.New(fmt.Sprintf("The run stopped early: the Docker disk has %s free, less than the %s of -min-free.", size(left), size(floor)),
				"Free space with `docker system prune` or `mise run dev:down`, which deletes the stack's data."))

			return
		}
	}
}

// size writes bytes for people.
func size(bytes int64) string {
	const mebibyte = int64(1) << 20

	if bytes >= gibibyte {
		return fmt.Sprintf("%.1f GiB", float64(bytes)/float64(gibibyte))
	}

	return fmt.Sprintf("%d MiB", bytes/mebibyte)
}
