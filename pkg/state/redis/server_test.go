package redis_test

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// defaultImage is the server the tests start when they need one with
// settings of its own. AIGW_TEST_REDIS_IMAGE names another, which is how the
// oldest Redis the gateway supports is tested.
const defaultImage = "valkey/valkey:8.1-alpine"

// startServer runs a Redis or Valkey of its own in Docker and returns its
// address. The files are written into the container before the server
// starts, under /run/aigw, without a mount. The test is skipped where there
// is no Docker, except in CI.
func startServer(t *testing.T, files map[string]string, arguments ...string) string {
	t.Helper()

	image := cmp.Or(os.Getenv("AIGW_TEST_REDIS_IMAGE"), defaultImage)

	server := "valkey-server"
	if strings.HasPrefix(image, "redis:") {
		server = "redis-server"
	}

	run := make([]string, 0, 16+2*len(files)+len(arguments))
	run = append(run, "run", "--detach", "--rm", "--publish", "127.0.0.1::6379")
	script := "mkdir -p /run/aigw && cd /run/aigw"

	for name, content := range files {
		variable := "AIGW_FILE_" + strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(name))
		run = append(run, "--env", variable+"="+content)
		script += ` && printf '%s\n' "$` + variable + `" > ` + name
	}

	script += ` && exec ` + server + ` --save "" --appendonly no "$@"`
	run = append(run, image, "sh", "-c", script, "sh")
	run = append(run, arguments...)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	started, startErr := exec.CommandContext(ctx, "docker", run...).Output()
	if startErr != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("docker can't start %s: %v", image, startErr)
		}

		t.Skipf("docker can't start %s: %v", image, startErr)
	}

	container := strings.TrimSpace(string(started))

	t.Cleanup(func() {
		_ = exec.CommandContext(context.WithoutCancel(ctx), "docker", "rm", "--force", container).Run()
	})

	published, portErr := exec.CommandContext(ctx, "docker", "port", container, "6379/tcp").Output()
	if portErr != nil {
		t.Fatalf("the port of %s is unknown: %v", image, portErr)
	}

	address, _, _ := strings.Cut(strings.TrimSpace(string(published)), "\n")

	// The port is published before the server listens, so its own word
	// counts.
	var said []byte

	for range 100 {
		said, _ = exec.CommandContext(ctx, "docker", "logs", container).CombinedOutput()
		if strings.Contains(string(said), "Ready to accept connections") {
			return address
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("%s doesn't listen on %s: %s", image, address, said)

	return ""
}
