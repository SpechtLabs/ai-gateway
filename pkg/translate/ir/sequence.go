package ir

// Sequence lets one block through at a time. Providers can send parallel
// tool calls mixed, but clients of Messages expect one after the other.
type Sequence struct {
	emit    func(Event)
	open    []int
	waiting map[int][]Event
}

// NewSequence returns a sequence that passes events on to emit.
func NewSequence(emit func(Event)) *Sequence {
	return &Sequence{emit: emit, waiting: map[int][]Event{}}
}

// Send passes on an event of the block with this key, or keeps it until the
// blocks that were opened earlier are closed.
func (sequence *Sequence) Send(key int, event Event) {
	if event.Kind == EventOpen {
		sequence.open = append(sequence.open, key)
	}

	if len(sequence.open) == 0 || sequence.open[0] != key {
		sequence.waiting[key] = append(sequence.waiting[key], event)

		return
	}

	sequence.emit(event)

	if event.Kind == EventClose {
		sequence.open = sequence.open[1:]
		sequence.next()
	}
}

// next passes on what the following blocks had to wait with.
func (sequence *Sequence) next() {
	for len(sequence.open) > 0 {
		key := sequence.open[0]
		events := sequence.waiting[key]
		delete(sequence.waiting, key)

		closed := false

		for _, event := range events {
			sequence.emit(event)
			closed = closed || event.Kind == EventClose
		}

		if !closed {
			return
		}

		sequence.open = sequence.open[1:]
	}
}
