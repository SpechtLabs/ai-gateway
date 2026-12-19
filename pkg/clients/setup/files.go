package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Machine is where the files are: a person's home, their environment, and
// the file in which this package keeps its Records.
type Machine struct {
	// Home is the person's home directory.
	Home string

	// Lookup reads the environment.
	Lookup Lookup

	// State is the file with the Records, such as
	// `~/.config/aigw/setup.json`.
	State string
}

// Result says what happened to one file.
type Result struct {
	// Client is the name of the program the file belongs to.
	Client string `json:"client"`

	// Title is the program's name in sentences.
	Title string `json:"title"`

	// Path is the file.
	Path string `json:"path"`

	// Changed is false when the file already was as it should be.
	Changed bool `json:"changed"`

	// Backup is the copy of the file as it was, if there was one.
	Backup string `json:"backup,omitempty"`

	// Content is what the file holds now, or would hold after a dry run.
	Content string `json:"content,omitempty"`
}

// records is the content of the state file: a Record for each file.
type records map[string]Record

// Update merges the plan into the file of one client. With dryRun it only
// reports what it would write. The file as it was is kept beside it with
// the ending `.bak`.
func (machine Machine) Update(client Client, plan Plan, dryRun bool) (Result, humane.Error) {
	return machine.change(client, dryRun, func(existing []byte, before Record) ([]byte, *Record, humane.Error) {
		written, after, applyErr := client.Apply(existing, plan, before)

		return written, &after, applyErr
	})
}

// Remove takes out of the file of one client what Update wrote.
func (machine Machine) Remove(client Client, dryRun bool) (Result, humane.Error) {
	return machine.change(client, dryRun, func(existing []byte, before Record) ([]byte, *Record, humane.Error) {
		// A file that isn't there has nothing to take out, and stays away.
		if len(existing) == 0 {
			return existing, nil, nil
		}

		written, removeErr := client.Remove(existing, before)

		return written, nil, removeErr
	})
}

// change runs one edit of a client's file and keeps the Records in step.
// The edit returns the Record to keep, or nil to forget the file.
func (machine Machine) change(client Client, dryRun bool, edit func([]byte, Record) ([]byte, *Record, humane.Error)) (Result, humane.Error) {
	result := Result{Client: client.Name(), Title: client.Title(), Path: client.Path(machine.Home, machine.Lookup)}

	existing, readErr := os.ReadFile(result.Path)
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		return result, humane.Wrap(readErr, "The file "+result.Path+" can't be read.", "Check its permissions.")
	}

	known, stateErr := machine.load()
	if stateErr != nil {
		return result, stateErr
	}

	written, after, editErr := edit(existing, known[result.Path])
	if editErr != nil {
		return result, editErr
	}

	result.Changed, result.Content = !bytes.Equal(existing, written), string(written)
	if dryRun {
		return result, nil
	}

	if result.Changed {
		backup, writeErr := replace(result.Path, existing, written)
		if writeErr != nil {
			return result, writeErr
		}

		result.Backup = backup
	}

	// The Record is saved after the file, so that it never names entries
	// that were not written.
	delete(known, result.Path)

	if after != nil {
		known[result.Path] = *after
	}

	return result, machine.save(known)
}

// replace writes the file and returns the copy of what it held before. It
// writes beside the file and renames, so that a program reading it never
// sees half of it.
func replace(path string, existing, written []byte) (string, humane.Error) {
	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
		return "", humane.Wrap(mkdirErr, "The directory of "+path+" can't be created.", "Check the permissions of your home directory.")
	}

	backup := ""

	if len(existing) > 0 {
		backup = path + ".bak"
		//nolint:gosec // The path is the client's own configuration file.
		if backupErr := os.WriteFile(backup, existing, 0o600); backupErr != nil {
			return "", humane.Wrap(backupErr, "The copy "+backup+" can't be written.", "Check the permissions of the directory.")
		}
	}

	temporary := path + ".aigw-new"
	if writeErr := os.WriteFile(temporary, written, 0o600); writeErr != nil {
		return "", humane.Wrap(writeErr, "The file "+path+" can't be written.", "Check the permissions of the directory.")
	}

	if renameErr := os.Rename(temporary, path); renameErr != nil {
		return "", humane.Wrap(renameErr, "The file "+path+" can't be replaced.", "Check the permissions of the directory.")
	}

	return backup, nil
}

func (machine Machine) load() (records, humane.Error) {
	known := records{}

	content, readErr := os.ReadFile(machine.State)
	if errors.Is(readErr, fs.ErrNotExist) {
		return known, nil
	}

	if readErr != nil {
		return nil, humane.Wrap(readErr, "The file "+machine.State+" can't be read.", "Check its permissions.")
	}

	if decodeErr := json.Unmarshal(content, &known); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "The file "+machine.State+" isn't valid JSON.",
			"Remove it and run the command again. Entries of models that are gone then stay in your files until you delete them.")
	}

	return known, nil
}

func (machine Machine) save(known records) humane.Error {
	if len(known) == 0 {
		if removeErr := os.Remove(machine.State); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			return humane.Wrap(removeErr, "The file "+machine.State+" can't be removed.", "Check the permissions of the directory.")
		}

		return nil
	}

	// A Record holds strings only, so it always has a JSON form.
	content, _ := json.MarshalIndent(known, "", "  ") //nolint:errchkjson // See above.

	_, writeErr := replace(machine.State, nil, append(content, '\n'))

	return writeErr
}
