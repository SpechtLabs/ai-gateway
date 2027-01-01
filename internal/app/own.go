package app

import (
	"context"
	"fmt"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state/snapshot"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

// own are the versions of the documents a process reads from its own
// files: the policies and the limits of single users. A process that runs
// the worker's jobs next to the gateway decides with these and with no
// others. Without this, a process of the deployment before, which still
// runs for a moment and publishes its own files every minute, could put its
// older rules back, and the new process would decide with them until its
// own next turn.
//
// A nil one belongs to a process that reads no files, and limits nothing.
type own struct {
	mutex    sync.RWMutex
	versions map[string]string
}

func newOwn() *own {
	return &own{versions: map[string]string{}}
}

// note remembers the content a document has in the files right now.
func (own *own) note(name string, content []byte) {
	if own == nil {
		return
	}

	own.mutex.Lock()
	defer own.mutex.Unlock()

	own.versions[name] = worker.Version(content)
}

// limit makes a watcher take only the version of a document that the files
// of this process hold.
func (own *own) limit(watcher *snapshot.Watcher, name string) {
	if own == nil {
		return
	}

	watcher.Accept(name, func(version string) bool {
		own.mutex.RLock()
		defer own.mutex.RUnlock()

		mine, read := own.versions[name]

		return !read || mine == version
	})
}

// read looks at every document once, before the process answers anything.
// A file that can't be read or used stops the start: the process would
// otherwise decide with whatever an earlier deployment published, under a
// configuration that is already the new one.
func (own *own) read(ctx context.Context, documents []worker.Document) humane.Error {
	for _, document := range documents {
		content, readErr := document.Read(ctx)
		if readErr != nil {
			return humane.Wrap(readErr, fmt.Sprintf("The %s can't be read, so the gateway doesn't start.", document.Name), readErr.Advice()...)
		}

		// Check notes the version.
		if checkErr := document.Check(content); checkErr != nil {
			return humane.Wrap(checkErr, fmt.Sprintf("The %s can't be used, so the gateway doesn't start.", document.Name), checkErr.Advice()...)
		}
	}

	return nil
}

// readOwn makes the process decide with the policies and the limits it can
// read itself, from its first request on, and reads them once. Call it
// before any role looks at what an earlier deployment published.
func (connections *connections) readOwn(ctx context.Context, settings *config.Config) humane.Error {
	connections.own = newOwn()

	return connections.own.read(ctx, connections.documents(settings))
}
