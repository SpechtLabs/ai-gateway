package transport

import (
	"context"
	"io"
	"time"
)

// watchdog cancels a call that makes no progress.
type watchdog struct {
	timer  *time.Timer
	cancel context.CancelFunc
}

func newWatchdog(timeout time.Duration, cancel context.CancelFunc) *watchdog {
	return &watchdog{timer: time.AfterFunc(timeout, cancel), cancel: cancel}
}

// reset gives the call more time.
func (watchdog *watchdog) reset(timeout time.Duration) {
	watchdog.timer.Reset(timeout)
}

// stop ends the watch and releases the call.
func (watchdog *watchdog) stop() {
	watchdog.timer.Stop()
	watchdog.cancel()
}

// watchedBody resets the watchdog on every read that returns something.
type watchedBody struct {
	body     io.ReadCloser
	watchdog *watchdog
	idle     time.Duration
}

// Read implements io.Reader.
func (watched *watchedBody) Read(buffer []byte) (int, error) {
	count, readErr := watched.body.Read(buffer)
	if count > 0 {
		watched.watchdog.reset(watched.idle)
	}

	return count, readErr //nolint:wrapcheck // io.Reader has to return io.EOF as it is.
}

// Close implements io.Closer.
func (watched *watchedBody) Close() error {
	watched.watchdog.stop()

	return watched.body.Close() //nolint:wrapcheck // The signature belongs to io.Closer.
}
