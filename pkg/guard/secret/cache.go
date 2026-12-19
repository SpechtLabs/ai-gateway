package secret

import (
	"container/list"
	"hash/maphash"
	"sync"
)

// Match is a secret inside a block. It says where, never what.
type Match struct {
	// Detector is the kind of secret.
	Detector string

	// Start and End are positions in the block.
	Start, End int
}

// Cache remembers which blocks were scanned and where the secrets were. It
// must not keep the blocks. Implementations are safe for concurrent use.
type Cache interface {
	// Get returns the matches of a block. The second result is false when
	// this version of the detectors hasn't scanned the block yet.
	Get(version string, block []byte) ([]Match, bool)

	// Put remembers the matches of a block, also when there are none.
	Put(version string, block []byte, matches []Match)
}

var _ Cache = (*Memory)(nil)

// Memory is a cache in this process that forgets what wasn't used for the
// longest time.
type Memory struct {
	seeds [2]maphash.Seed
	size  int

	mutex   sync.Mutex
	entries map[blockKey]*list.Element
	recent  *list.List
}

// blockKey is a hash of a block and the detector version. The seeds are
// random in every process, so nobody can construct two blocks with the same
// key, and 128 bits rule out accidents.
type blockKey [2]uint64

// entry is what the list holds.
type entry struct {
	key     blockKey
	matches []Match
}

// NewMemory returns a cache for a number of blocks. One takes about 200
// bytes.
func NewMemory(size int) *Memory {
	return &Memory{
		seeds: [2]maphash.Seed{maphash.MakeSeed(), maphash.MakeSeed()}, size: max(size, 1),
		entries: map[blockKey]*list.Element{}, recent: list.New(),
	}
}

// Get implements Cache.
func (memory *Memory) Get(version string, block []byte) ([]Match, bool) {
	key := memory.key(version, block)

	memory.mutex.Lock()
	defer memory.mutex.Unlock()

	element, known := memory.entries[key]
	if !known {
		return nil, false
	}

	memory.recent.MoveToFront(element)

	stored, isEntry := element.Value.(entry)

	return stored.matches, isEntry
}

// Put implements Cache.
func (memory *Memory) Put(version string, block []byte, matches []Match) {
	key := memory.key(version, block)

	memory.mutex.Lock()
	defer memory.mutex.Unlock()

	if element, known := memory.entries[key]; known {
		element.Value = entry{key: key, matches: matches}
		memory.recent.MoveToFront(element)

		return
	}

	memory.entries[key] = memory.recent.PushFront(entry{key: key, matches: matches})

	if memory.recent.Len() <= memory.size {
		return
	}

	if oldest, isEntry := memory.recent.Remove(memory.recent.Back()).(entry); isEntry {
		delete(memory.entries, oldest.key)
	}
}

func (memory *Memory) key(version string, block []byte) blockKey {
	var key blockKey
	for index, seed := range memory.seeds {
		key[index] = maphash.Bytes(seed, block) ^ maphash.String(seed, version)
	}

	return key
}
