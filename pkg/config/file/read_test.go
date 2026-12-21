package file_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config/file"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/config/remote"
)

// shelf is a bucket or a disk with a few files. It remembers what was asked
// for, because a wrong reference is what broke a pinned configuration.
type shelf struct {
	files map[string]string
	asked []string
}

var _ file.Reader = (*shelf)(nil)

// Read implements file.Reader.
func (shelf *shelf) Read(_ context.Context, reference string) ([]byte, humane.Error) {
	shelf.asked = append(shelf.asked, reference)

	content, stored := shelf.files[reference]
	if !stored {
		return nil, remote.ErrMissing
	}

	return []byte(content), nil
}

func TestRead(t *testing.T) {
	t.Parallel()

	const configuration = "server: { publicURL: \"https://ai.example.com\" }\n"

	encoded, encodeErr := (&lock.File{Upstreams: map[string][]lock.Model{"a": {{Model: "llama-4", ID: "meta.llama-4"}}}}).Encode()
	if encodeErr != nil {
		t.Fatal(encodeErr.Display())
	}

	bundle := string(lock.Bundle([]byte(configuration), encoded))

	cases := []struct {
		name       string
		path       string
		files      map[string]string
		wantLocked bool
		wantAsked  []string
	}{
		{name: "pinned bundle", path: "gs://b/aigw.yaml#17", files: map[string]string{"gs://b/aigw.yaml#17": bundle}, wantLocked: true, wantAsked: []string{"gs://b/aigw.yaml#17"}},
		{name: "pinned without a lock file", path: "gs://b/aigw.yaml#17", files: map[string]string{"gs://b/aigw.yaml#17": configuration, "gs://b/aigw.lock.yaml": string(encoded)}, wantAsked: []string{"gs://b/aigw.yaml#17"}},
		{name: "object with a lock file beside it", path: "gs://b/aigw.yaml", files: map[string]string{"gs://b/aigw.yaml": configuration, "gs://b/aigw.lock.yaml": string(encoded)}, wantLocked: true, wantAsked: []string{"gs://b/aigw.yaml", "gs://b/aigw.lock.yaml"}},
		{name: "file with a lock file beside it", path: "aigw.yaml", files: map[string]string{"aigw.yaml": configuration, "aigw.lock.yaml": string(encoded)}, wantLocked: true, wantAsked: []string{"aigw.yaml", "aigw.lock.yaml"}},
		{name: "file without one", path: "aigw.yaml", files: map[string]string{"aigw.yaml": configuration}, wantAsked: []string{"aigw.yaml", "aigw.lock.yaml"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			reader := &shelf{files: tc.files}

			settings, locked, readErr := file.Read(t.Context(), reader, tc.path, func(string) (string, bool) { return "", false })
			if readErr != nil {
				t.Fatal(readErr.Display())
			}

			if settings.Server.PublicURL != "https://ai.example.com" {
				t.Errorf("publicURL = %q", settings.Server.PublicURL)
			}

			if got := len(locked.Upstreams) > 0; got != tc.wantLocked {
				t.Errorf("a lock file was read: %t, want %t", got, tc.wantLocked)
			}

			if !slices.Equal(reader.asked, tc.wantAsked) {
				t.Errorf("asked for %q, want %q", reader.asked, tc.wantAsked)
			}
		})
	}
}

// Whoever uploads the configuration alone learns how to upload both.
func TestPinnedWithoutLockFileSaysHow(t *testing.T) {
	t.Parallel()

	settings, locked, readErr := file.Read(t.Context(), &shelf{files: map[string]string{"gs://b/aigw.yaml#17": "models: [{ name: llama-4 }]\n"}}, "gs://b/aigw.yaml#17", func(string) (string, bool) { return "", false })
	if readErr != nil {
		t.Fatal(readErr.Display())
	}

	_, completeErr := file.CompleteFrom("gs://b/aigw.yaml#17", settings, locked)
	if completeErr == nil || !strings.Contains(completeErr.Display(), "aigw config bundle") {
		t.Errorf("error = %v, want the advice to bundle", completeErr)
	}
}
