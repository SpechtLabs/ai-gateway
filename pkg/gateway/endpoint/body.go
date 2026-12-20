package endpoint

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"golang.org/x/sync/semaphore"
)

const (
	defaultBodyLimit   = 64 << 20
	defaultBufferLimit = 1 << 30

	// bodyTimeout is how long a client may take to send its request.
	bodyTimeout = 2 * time.Minute
)

// bodies reads request bodies and bounds the memory for all of them.
type bodies struct {
	single int64
	memory *semaphore.Weighted
	clock  func() time.Time
}

func newBodies(single, all int64) *bodies {
	return &bodies{single: single, memory: semaphore.NewWeighted(all), clock: time.Now}
}

// read returns the body and a function that gives its memory back. The
// function can be called more than once.
func (bodies *bodies) read(writer http.ResponseWriter, request *http.Request) ([]byte, func(), int, humane.Error) {
	if encoding := request.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		return nil, nil, http.StatusUnsupportedMediaType, humane.New(fmt.Sprintf("Request bodies in the encoding %q are not supported.", encoding), "Send the body uncompressed.")
	}

	tooLarge := humane.New(fmt.Sprintf("The request is larger than %d MiB.", bodies.single>>20), "Send a shorter conversation or smaller files.")
	if request.ContentLength > bodies.single {
		return nil, nil, http.StatusRequestEntityTooLarge, tooLarge
	}

	// An unknown length counts as the largest possible one.
	reserved := request.ContentLength
	if reserved < 0 {
		reserved = bodies.single
	}

	if !bodies.memory.TryAcquire(reserved) {
		return nil, nil, http.StatusServiceUnavailable, humane.New("The gateway is busy.", "Try again in a few seconds.")
	}

	release := sync.OnceFunc(func() { bodies.memory.Release(reserved) })

	// Without support for deadlines, the server's own timeouts apply.
	controller := http.NewResponseController(writer)
	_ = controller.SetReadDeadline(bodies.clock().Add(bodyTimeout))

	// The announced length is reserved already, so one piece of memory of
	// that size holds the body. Growing step by step takes twice as much.
	buffer := bytes.NewBuffer(make([]byte, 0, max(request.ContentLength, 0)+bytes.MinRead))
	_, readErr := buffer.ReadFrom(http.MaxBytesReader(writer, request.Body, bodies.single))
	body := buffer.Bytes()
	_ = controller.SetReadDeadline(time.Time{})

	if readErr != nil {
		release()

		if _, isTooLarge := errors.AsType[*http.MaxBytesError](readErr); isTooLarge {
			return nil, nil, http.StatusRequestEntityTooLarge, tooLarge
		}

		return nil, nil, http.StatusBadRequest, humane.Wrap(readErr, "The request body could not be read.", "Send it again.")
	}

	return body, release, 0, nil
}
