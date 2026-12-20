package login

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/zalando/go-keyring"
)

const (
	// sessionFileMode lets only the owner read the session.
	sessionFileMode fs.FileMode = 0o600

	// sessionDirMode lets only the owner list the directory of the session.
	sessionDirMode fs.FileMode = 0o700

	// othersMode are the bits that let anyone but the owner in.
	othersMode fs.FileMode = 0o077
)

// sessionFile keeps the session in a file that only its owner can read. It
// stands in for the keychain on a machine that has none: a server, a
// container, a runner of a pipeline. A keychain encrypts what it keeps and a
// file doesn't, so a Store uses this only when no keychain answers.
type sessionFile struct {
	path string
}

var _ Keychain = sessionFile{}

// Get implements Keychain.
func (file sessionFile) Get(_, user string) (string, error) { //nolint:golint-sl,nolintlint // Keychain has this signature.
	secrets, readErr := file.read()
	if readErr != nil {
		return "", readErr //nolint:golint-sl,nolintlint // read explains itself.
	}

	secret, found := secrets[user]
	if !found {
		return "", keyring.ErrNotFound
	}

	return secret, nil
}

// Set implements Keychain.
func (file sessionFile) Set(_, user, secret string) error { //nolint:golint-sl,nolintlint // Keychain has this signature.
	secrets, readErr := file.read()
	if readErr != nil {
		return readErr //nolint:golint-sl,nolintlint // read explains itself.
	}

	secrets[user] = secret

	return file.write(secrets)
}

// Delete implements Keychain. The file goes with its last secret.
func (file sessionFile) Delete(_, user string) error { //nolint:golint-sl,nolintlint // Keychain has this signature.
	secrets, readErr := file.read()
	if readErr != nil {
		return readErr //nolint:golint-sl,nolintlint // read explains itself.
	}

	if _, found := secrets[user]; !found {
		return keyring.ErrNotFound
	}

	delete(secrets, user)

	if len(secrets) > 0 {
		return file.write(secrets)
	}

	if removeErr := os.Remove(file.path); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		return humane.Wrap(removeErr, "The session file "+file.path+" could not be removed.", "Delete it yourself: it holds your sign-in.")
	}

	return nil
}

// exists says whether there is a session file.
func (file sessionFile) exists() bool {
	_, statErr := os.Stat(file.path)

	return statErr == nil
}

// read returns the secrets of the file, and none when there is no file. It
// refuses a file that others can read, as SSH does with a private key.
func (file sessionFile) read() (map[string]string, error) {
	secrets := map[string]string{}

	details, statErr := os.Stat(file.path)
	if errors.Is(statErr, fs.ErrNotExist) {
		return secrets, nil
	}

	if statErr != nil {
		return nil, humane.Wrap(statErr, "The session file "+file.path+" can't be read.", "Check the permissions of its directory.")
	}

	if details.Mode().Perm()&othersMode != 0 {
		return nil, humane.New("The session file "+file.path+" can be read by other users of this machine, so aigw doesn't trust it.",
			"Sign in again, which replaces it: `rm "+file.path+" && aigw login`.")
	}

	content, readErr := os.ReadFile(file.path)
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The session file "+file.path+" can't be read.", "Check its permissions.")
	}

	if decodeErr := json.Unmarshal(content, &secrets); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "The session file "+file.path+" is damaged.", "Sign in again, which replaces it: `rm "+file.path+" && aigw login`.")
	}

	return secrets, nil
}

// write replaces the file in one step, so that a reader never finds half
// of a session.
func (file sessionFile) write(secrets map[string]string) error {
	failed := func(cause error) error {
		return humane.Wrap(cause, "The session file "+file.path+" could not be written.", "Check that you may write to its directory, or set XDG_STATE_HOME to one where you may.")
	}

	content, encodeErr := json.Marshal(secrets)
	if encodeErr != nil {
		return failed(encodeErr)
	}

	directory := filepath.Dir(file.path)
	if mkdirErr := os.MkdirAll(directory, sessionDirMode); mkdirErr != nil {
		return failed(mkdirErr)
	}

	// A file from CreateTemp has the mode 0600 from the start.
	draft, createErr := os.CreateTemp(directory, ".session-*")
	if createErr != nil {
		return failed(createErr)
	}
	defer func() { _ = os.Remove(draft.Name()) }()

	_, writeErr := draft.Write(content)
	if closeErr := draft.Close(); writeErr != nil || closeErr != nil {
		return failed(errors.Join(writeErr, closeErr))
	}

	if chmodErr := os.Chmod(draft.Name(), sessionFileMode); chmodErr != nil {
		return failed(chmodErr)
	}

	if renameErr := os.Rename(draft.Name(), file.path); renameErr != nil {
		return failed(renameErr)
	}

	return nil
}
