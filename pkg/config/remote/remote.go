// Package remote reads deployment files from the local disk or from Google
// Cloud Storage, whose references look like `gs://bucket/object#generation`.
// With a generation, every replica of a revision reads the same content,
// whatever was uploaded since.
package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
)

const (
	// storageURL is Cloud Storage's JSON API.
	// https://cloud.google.com/storage/docs/json_api/v1/objects/get
	storageURL = "https://storage.googleapis.com"

	prefix   = "gs://"
	timeout  = 30 * time.Second
	maxBytes = 32 << 20
)

// ErrMissing means that there is no such file.
var ErrMissing = humane.New("The file doesn't exist.", "Check the path and the generation.")

// Reader reads files.
type Reader struct {
	login  credential.Login
	base   string
	client *http.Client
}

// Option configures a Reader.
type Option func(*Reader)

// WithStorageURL replaces the address of Cloud Storage.
func WithStorageURL(address string) Option {
	return func(reader *Reader) { reader.base = address }
}

// New returns a reader that logs in to Cloud Storage with the login.
func New(login credential.Login, options ...Option) *Reader {
	reader := &Reader{login: login, base: storageURL, client: &http.Client{Timeout: timeout}}
	for _, option := range options {
		option(reader)
	}

	return reader
}

// Is reports whether a reference leads to Cloud Storage.
func Is(reference string) bool {
	return strings.HasPrefix(reference, prefix)
}

// Pinned reports whether a reference names one generation of an object.
func Pinned(reference string) bool {
	return Is(reference) && strings.Contains(reference, "#")
}

// Near turns a path that is relative to another file into a full one.
func Near(file, path string) string {
	if path == "" || Is(path) || Is(file) || filepath.IsAbs(path) {
		return path
	}

	return filepath.Join(filepath.Dir(file), path)
}

// Read returns the content. The error is ErrMissing if there is no such
// file.
func (reader *Reader) Read(ctx context.Context, reference string) ([]byte, humane.Error) {
	if Is(reference) {
		return reader.download(ctx, reference)
	}

	content, readErr := os.ReadFile(reference) //nolint:gosec // The operator chooses the file.

	switch {
	case errors.Is(readErr, fs.ErrNotExist):
		return nil, missing(reference)
	case readErr != nil:
		return nil, humane.Wrap(readErr, fmt.Sprintf("The file %q can't be read.", reference), "Check its permissions.")
	default:
		return content, nil
	}
}

func (reader *Reader) download(ctx context.Context, reference string) ([]byte, humane.Error) {
	location, generation, _ := strings.Cut(strings.TrimPrefix(reference, prefix), "#")

	bucket, object, complete := strings.Cut(location, "/")
	if !complete || bucket == "" || object == "" {
		return nil, humane.New(fmt.Sprintf("%q is not a complete reference.", reference), "Write it as `gs://bucket/object` or `gs://bucket/object#generation`.")
	}

	query := url.Values{"alt": {"media"}}
	if generation != "" {
		query.Set("generation", generation)
	}

	address := reader.base + "/storage/v1/b/" + url.PathEscape(bucket) + "/o/" + url.PathEscape(object) + "?" + query.Encode()

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if requestErr != nil {
		return nil, humane.Wrap(requestErr, fmt.Sprintf("%q is not a valid reference.", reference), "Check it for typos.")
	}

	if loginErr := reader.login.Apply(ctx, request, nil); loginErr != nil {
		return nil, humane.Wrap(loginErr, "The gateway can't log in to Cloud Storage.", "Check the service account it runs as.")
	}

	response, sendErr := reader.client.Do(request)
	if sendErr != nil {
		return nil, humane.Wrap(sendErr, "Cloud Storage doesn't answer.", "Check the network.")
	}

	defer func() { _ = response.Body.Close() }()

	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, missing(reference)
	default:
		return nil, humane.New(fmt.Sprintf("Cloud Storage refused %q with the status %d.", reference, response.StatusCode),
			"Give the service account the role `roles/storage.objectViewer` on the bucket.")
	}

	content, readErr := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if readErr != nil || len(content) > maxBytes {
		return nil, humane.New(fmt.Sprintf("%q could not be read to its end.", reference), fmt.Sprintf("It may have up to %d MiB.", maxBytes>>20))
	}

	return content, nil
}

// missingFile is the error for one file that isn't there. It is ErrMissing
// for errors.Is and shows no cause, which would only say the same again.
type missingFile struct {
	reference string
}

var _ humane.Error = (*missingFile)(nil)

func missing(reference string) humane.Error {
	return &missingFile{reference: reference}
}

// Error implements humane.Error.
func (problem *missingFile) Error() string {
	return fmt.Sprintf("There is no file %q.", problem.reference)
}

// Advice implements humane.Error.
func (problem *missingFile) Advice() []string {
	if Is(problem.reference) {
		return []string{"Check the bucket, the path and the generation."}
	}

	return []string{"Check the path."}
}

// Cause implements humane.Error.
func (*missingFile) Cause() error { return nil } //nolint:golint-sl,nolintlint // humane.Error has this signature.

// Display implements humane.Error.
func (problem *missingFile) Display() string {
	return humane.New(problem.Error(), problem.Advice()...).Display()
}

// Is makes the error ErrMissing for errors.Is.
func (*missingFile) Is(target error) bool { //nolint:golint-sl,nolintlint // errors.Is asks for this signature.
	return target == error(ErrMissing) //nolint:errorlint // The comparison is what errors.Is delegates here.
}
