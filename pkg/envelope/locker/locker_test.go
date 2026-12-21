package locker_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/locker"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const marker = "the-prompt-nobody-may-find"

func key(id string, fill byte) keyring.Key {
	return keyring.Key{ID: id, Secret: bytes.Repeat([]byte{fill}, keyring.KeySize)}
}

func sample() state.Content {
	return state.Content{
		RequestID: "01a29428-3904-7704-86ed-7feaaa97b8eb", StartedAt: time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC), User: "entra:eva",
		Sent:      state.Body{Format: "messages", Text: `{"content":"` + marker + `"}`, Headers: map[string][]string{"User-Agent": {marker}}},
		Forwarded: &state.Body{Format: "chat", Text: marker, Truncated: true, Bytes: 9000},
		Answer:    &state.Body{Format: "messages", Text: marker},
	}
}

func TestLocker(t *testing.T) {
	t.Parallel()

	first := locker.New(keyring.New("one", []keyring.Key{key("one", 1)}))
	rotated := locker.New(keyring.New("two", []keyring.Key{key("one", 1), key("two", 2)}))
	other := locker.New(keyring.New("two", []keyring.Key{key("two", 2)}))
	wrong := locker.New(keyring.New("one", []keyring.Key{key("one", 9)}))

	cases := []struct {
		name   string
		opener *locker.Locker
		change func(sealed *state.Content)
		// wantErr is a part of the problem, and empty where it opens.
		wantErr string
	}{
		{name: "opens what it sealed", opener: first},
		{name: "opens with an older key after a rotation", opener: rotated},
		{name: "a gateway without the key says which", opener: other, wantErr: `sealed with the key "one"`},
		{name: "another key under the same name", opener: wrong, wantErr: "can't be opened"},
		{name: "the content of another request", opener: first, change: func(sealed *state.Content) { sealed.RequestID = "another" }, wantErr: "can't be opened"},
		{name: "the content of another person", opener: first, change: func(sealed *state.Content) { sealed.User = "entra:sam" }, wantErr: "can't be opened"},
		{name: "a changed byte", opener: first, change: func(sealed *state.Content) { sealed.Sealed = sealed.Sealed[:len(sealed.Sealed)-2] + "AA" }, wantErr: "can't be opened"},
		{name: "half of it", opener: first, change: func(sealed *state.Content) { sealed.Sealed = sealed.Sealed[:30] }, wantErr: "can't be opened"},
		{name: "something else", opener: first, change: func(sealed *state.Content) { sealed.Sealed = "plain text" }, wantErr: "can't be opened"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			sealed, sealErr := first.Seal(sample())
			if sealErr != nil {
				t.Fatalf("Seal() = %v", sealErr)
			}

			if tc.change != nil {
				tc.change(&sealed)
			}

			opened, openErr := tc.opener.Open(sealed)
			if tc.wantErr != "" {
				if openErr == nil || !strings.Contains(openErr.Error(), tc.wantErr) || !reflect.DeepEqual(opened, state.Content{}) {
					t.Fatalf("Open() = %+v, %v, want nothing and %q", opened, openErr, tc.wantErr)
				}

				return
			}

			if openErr != nil || !reflect.DeepEqual(opened, sample()) {
				t.Errorf("Open() = %+v, %v, want what was sealed", opened, openErr)
			}
		})
	}
}

// TestSealedContentHidesEverything checks what Redis and Postgres get: the
// request, the time and the user, and no byte of a body or a header.
func TestSealedContentHidesEverything(t *testing.T) {
	t.Parallel()

	sealing := locker.New(keyring.New("one", []keyring.Key{key("one", 1)}))

	sealed, sealErr := sealing.Seal(sample())
	if sealErr != nil {
		t.Fatalf("Seal() = %v", sealErr)
	}

	stored, _ := json.Marshal(sealed)
	if strings.Contains(string(stored), marker) || strings.Contains(string(stored), "User-Agent") || sealed.Answer != nil || sealed.Forwarded != nil {
		t.Errorf("stored = %s, want no body and no header", stored)
	}

	if sealed.RequestID != sample().RequestID || sealed.User != "entra:eva" || !sealed.StartedAt.Equal(sample().StartedAt) || !strings.HasPrefix(sealed.Sealed, "aigw.content.v1.one.") {
		t.Errorf("sealed = %+v, want the request, the user and the time readable", sealed)
	}

	again, _ := sealing.Seal(sample())
	if again.Sealed == sealed.Sealed {
		t.Error("two seals of the same content are the same text")
	}
}

// TestLockerWithoutKeys checks that a ring with a problem seals nothing,
// and that content from before sealing is still read.
func TestLockerWithoutKeys(t *testing.T) {
	t.Parallel()

	broken := locker.New(keyring.New("missing", nil))

	if sealed, sealErr := broken.Seal(sample()); sealErr == nil || !reflect.DeepEqual(sealed, state.Content{}) {
		t.Errorf("Seal() = %+v, %v, want nothing and a problem", sealed, sealErr)
	}

	if opened, openErr := broken.Open(sample()); openErr != nil || !reflect.DeepEqual(opened, sample()) {
		t.Errorf("Open() of unsealed content = %+v, %v, want it as it is", opened, openErr)
	}
}

// BenchmarkSeal measures what sealing costs a replica for each request,
// after the client has its answer.
func BenchmarkSeal(b *testing.B) {
	sealing := locker.New(keyring.New("one", []keyring.Key{key("one", 1)}))

	for _, size := range []int{4 << 10, 64 << 10, 256 << 10} {
		content := sample()
		content.Sent.Text = strings.Repeat("a prompt of a usual kind. ", size/26)
		content.Forwarded, content.Answer = nil, &state.Body{Format: "messages", Text: content.Sent.Text[:len(content.Sent.Text)/8]}

		b.Run(strconv.Itoa(size>>10)+"KiB", func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for b.Loop() {
				if _, sealErr := sealing.Seal(content); sealErr != nil {
					b.Fatal(sealErr)
				}
			}
		})
	}
}
