package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// lockWait is how long a run waits for another one to finish.
	lockWait = 10 * time.Second

	// lockRetry is the pause between attempts to get the lock.
	lockRetry = 50 * time.Millisecond

	// attempts is how often an edit starts again because the program
	// changed its file in the meantime.
	attempts = 3

	// privateMode is the mode of a file this package creates. The files
	// can hold secrets of other tools.
	privateMode = 0o600

	// byHand is the advice when a file can't be written.
	byHand = "If another tool such as home-manager or chezmoi writes this file, add the entries there: `aigw setup --dry-run` shows them."
)

// Machine is where the files are: a person's home, their environment, and
// the file in which this package keeps its Records.
type Machine struct {
	// Home is the person's home directory.
	Home string

	// Lookup reads the environment.
	Lookup Lookup

	// State is the file with the Records: `aigw/setup.json` below the
	// directory the operating system keeps settings in.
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

	// Target is the file that was written, if Path is a link to it.
	Target string `json:"target,omitempty"`

	// Changed is false when the file already was as it should be, the
	// version of `aigw` in SetupHeader aside.
	Changed bool `json:"changed"`

	// Refreshed is set when the version in SetupHeader was all that
	// differed. A run writes the new version without a word about it, and
	// a dry run would.
	Refreshed bool `json:"refreshed,omitempty"`

	// Unversioned is set when SetupHeader is all the file lacks, because
	// an `aigw` from before the header wrote it. That is a change like any
	// other for a run, and nothing that keeps the program from working.
	Unversioned bool `json:"unversioned,omitempty"`

	// Removed is set when the file is gone, because the gateway was all it
	// held.
	Removed bool `json:"removed,omitempty"`

	// Backup is the copy of the file as it was, if there was one.
	Backup string `json:"backup,omitempty"`

	// Content is what the file holds now, or would hold after a dry run.
	// A command that prints it passes it through Hide first.
	Content string `json:"content,omitempty"`

	// Findings name what the program's own checks noticed beside the file:
	// problems that keep it from using the gateway, and notes.
	Findings []Finding `json:"findings,omitempty"`

	// before is what the file held.
	before []byte
}

// Diff shows the lines the run changed, or would change after a dry run.
// The value of a line that holds a credential is hidden: a diff ends up in
// terminals, chats and tickets.
func (result Result) Diff() string {
	return Hide(Diff(string(result.before), result.Content))
}

// Hide replaces the value of every line of a settings file that holds a
// credential, for output that people paste and pipelines log. Headers
// count, because a person's own often carry a key. A value that names a
// variable or a command holds no credential and stays: it is what a person
// adds by hand.
func Hide(text string) string {
	return secretValue.ReplaceAllStringFunc(text, func(pair string) string {
		parts := secretValue.FindStringSubmatch(pair)

		value := pair[len(parts[1]) : len(pair)-len(parts[2])]
		if strings.HasPrefix(value, "{env:") || strings.HasPrefix(value, "!") || strings.HasPrefix(value, "$") || own.MatchString(value) {
			return pair
		}

		return parts[1] + "<hidden>" + parts[2]
	})
}

// secretValue finds the value of a key whose name ends like a credential's,
// in JSON and in TOML.
var secretValue = regexp.MustCompile(`(?i)((?:token|key|secret|password|authorization|headers)"?[ \t]*[:=][ \t]*")[^"\n]*(")`) //nolint:gochecknoglobals // A compiled pattern, never changed.

// own matches a value that holds SetupHeader and nothing else, which is
// what this package writes where a program keeps its headers on one line.
var own = regexp.MustCompile(`^` + SetupHeader + `: [0-9A-Za-z.+/-]+$`) //nolint:gochecknoglobals // A compiled pattern, never changed.

// records is the content of the state file: a Record for each file.
type records map[string]Record

// edit changes the content of a file.
type edit func(existing []byte, before Record) (edited, humane.Error)

// edited is what an edit made of a file.
type edited struct {
	// content is what the file should hold.
	content []byte

	// record is the Record to keep, or nil to forget the file.
	record *Record

	// refresh says that the version in SetupHeader is all that differs.
	refresh bool

	// unversioned says that SetupHeader is all that is missing.
	unversioned bool
}

// Update merges the plan into the file of one client. With dryRun it only
// reports what it would write. The file as it was is kept beside it with
// the ending `.bak`.
func (machine Machine) Update(ctx context.Context, client Client, plan Plan, dryRun bool) (Result, humane.Error) {
	var gone []string

	result, changeErr := machine.change(ctx, client, dryRun, func(existing []byte, before Record) (edited, humane.Error) {
		written, after, applyErr := client.Apply(existing, plan, before)
		gone = takenOut(before, after)
		after.Version = plan.Version

		if applyErr != nil {
			return edited{}, applyErr
		}

		made := edited{content: written, record: &after}
		if before.Version == "" {
			made.unversioned = onlyVersion(client, existing, plan, before)
		} else {
			made.refresh = onlyVersion(client, existing, plan, before)
		}

		return made, nil
	})
	if changeErr != nil {
		return result, changeErr
	}

	for _, name := range gone {
		result.Findings = append(result.Findings, Finding{Severity: Note, Text: fmt.Sprintf(
			"%s was in the file and would have kept %s from using the gateway, so it is taken out. `aigw setup --remove` puts it back.", name, client.Title())})
	}

	result.Findings = append(result.Findings, client.Check([]byte(result.Content), plan, machine.Lookup)...)

	return result, nil
}

// onlyVersion reports whether the file is what the plan asks for, written
// by another version of `aigw`: the plan with the version of the last run
// leaves the file as it is. A last run without a version was one from
// before SetupHeader, which wrote none.
func onlyVersion(client Client, existing []byte, plan Plan, before Record) bool {
	if len(existing) == 0 || before.Version == plan.Version {
		return false
	}

	plan.Version = before.Version

	same, _, applyErr := client.Apply(existing, plan, before)

	return applyErr == nil && bytes.Equal(same, existing)
}

// takenOut names the settings this run removed without writing one in
// their place: those a Record remembers as replaced for the first time,
// and that are none of the gateway's own.
func takenOut(before, after Record) []string {
	var names []string

	for name := range after.Replaced {
		_, written := after.Values[name]
		if _, earlier := before.Replaced[name]; !written && !earlier {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	return names
}

// Remove takes out of the file of one client what Update wrote. A file
// that Update created and that holds nothing else is deleted.
func (machine Machine) Remove(ctx context.Context, client Client, dryRun bool) (Result, humane.Error) {
	return machine.change(ctx, client, dryRun, func(existing []byte, before Record) (edited, humane.Error) {
		// A file that isn't there has nothing to take out, and stays away.
		if len(existing) == 0 {
			return edited{content: existing}, nil
		}

		written, removeErr := client.Remove(existing, before)

		return edited{content: written}, removeErr
	})
}

// Installed reports whether the program has a directory for its settings on
// this machine. Programs make it when they first run.
func (machine Machine) Installed(client Client) bool {
	info, statErr := os.Stat(filepath.Dir(client.Path(machine.Home, machine.Lookup)))

	return statErr == nil && info.IsDir()
}

// Known reports whether an earlier Update wrote the gateway into the
// client's file and no Remove took it out since.
func (machine Machine) Known(client Client) bool {
	known, loadErr := machine.load()
	if loadErr != nil {
		return false
	}

	_, isKnown := known[client.Path(machine.Home, machine.Lookup)]

	return isKnown
}

// change runs one edit of a client's file and keeps the Records in step.
// Only one run at a time changes files. If the program writes its file
// while the edit runs, the edit starts again with what the program wrote.
func (machine Machine) change(ctx context.Context, client Client, dryRun bool, change edit) (Result, humane.Error) {
	result := Result{Client: client.Name(), Title: client.Title(), Path: client.Path(machine.Home, machine.Lookup)}

	target, targetErr := resolve(result.Path)
	if targetErr != nil {
		return result, targetErr
	}

	if target != result.Path {
		result.Target = target
	}

	if !dryRun {
		unlock, lockErr := machine.lock(ctx)
		if lockErr != nil {
			return result, lockErr
		}
		defer unlock()
	}

	for range attempts {
		done, attemptErr := machine.attempt(&result, target, dryRun, change)
		if done || attemptErr != nil {
			return result, attemptErr
		}
	}

	return result, humane.New("The file "+target+" keeps changing.", "Close "+client.Title()+", then run the command again.")
}

// attempt reads the file, edits it and writes it. It reports false when the
// file changed between the reading and the writing.
func (machine Machine) attempt(result *Result, target string, dryRun bool, change edit) (bool, humane.Error) {
	existing, mode, readErr := read(target)
	if readErr != nil {
		return true, readErr
	}

	known, stateErr := machine.load()
	if stateErr != nil {
		return true, stateErr
	}

	before, wasKnown := known[result.Path]

	made, editErr := change(existing, before)
	if editErr != nil {
		return true, editErr
	}

	written, after := made.content, made.record
	differs := !bytes.Equal(existing, written)

	result.note(made, differs)
	result.Content, result.before = string(written), existing

	if dryRun {
		return true, nil
	}

	if differs {
		if current, _, _ := read(target); !bytes.Equal(current, existing) {
			return false, nil
		}

		forget := after == nil && before.Created && blank(written)
		if writeErr := result.write(target, mode, forget); writeErr != nil {
			return true, writeErr
		}
	}

	// The Record is saved after the file, so that it never names entries
	// that were not written.
	delete(known, result.Path)

	if after != nil {
		after.Created = before.Created || !wasKnown && mode == 0
		known[result.Path] = *after
	}

	return true, machine.save(known)
}

// note says what kind of difference an edit makes to the file.
func (result *Result) note(made edited, differs bool) {
	result.Changed = differs && !made.refresh
	result.Refreshed = differs && made.refresh
	result.Unversioned = differs && made.unversioned
}

// write puts the result on the disk: the copy of the file as it was beside
// the path the person knows, and the new content in the file itself. With
// forget, the file leaves.
func (result *Result) write(target string, mode fs.FileMode, forget bool) humane.Error {
	if mode != 0 && mode&0o200 == 0 {
		return humane.New("The file "+target+" is read-only.", byHand, "Or make it writable with `chmod u+w`, then run the command again.")
	}

	// A new version in SetupHeader is no reason to give up the copy of the
	// file as it was before the gateway.
	if len(result.before) > 0 && !result.Refreshed {
		backup := result.Path + ".bak"
		if backupErr := replace(backup, result.before, privateMode); backupErr != nil {
			return backupErr
		}

		result.Backup = backup
	}

	if forget {
		if removeErr := os.Remove(target); removeErr != nil {
			return humane.Wrap(removeErr, "The file "+target+" can't be removed.", "Check the permissions of the directory.")
		}

		result.Removed, result.Content = true, ""

		return nil
	}

	if mode == 0 {
		mode = privateMode
	}

	return replace(target, []byte(result.Content), mode)
}

// lock keeps a second run away until this one is done.
func (machine Machine) lock(ctx context.Context) (func(), humane.Error) {
	if mkdirErr := os.MkdirAll(filepath.Dir(machine.State), 0o700); mkdirErr != nil {
		return nil, humane.Wrap(mkdirErr, "The directory of "+machine.State+" can't be created.", "Check the permissions of your home directory.")
	}

	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()

	lock := flock.New(machine.State + ".lock")
	if locked, lockErr := lock.TryLockContext(ctx, lockRetry); !locked {
		return nil, humane.Wrap(lockErr, "Another `aigw setup` is still running.", "Wait until it is done, then run the command again.")
	}

	return func() { _ = lock.Unlock() }, nil
}

// resolve follows a link to the file it stands for, so that the link stays
// a link. People keep these files in a repository and link them into place.
func resolve(path string) (string, humane.Error) {
	info, statErr := os.Lstat(path)
	if statErr != nil || info.Mode()&fs.ModeSymlink == 0 {
		return path, nil
	}

	target, resolveErr := filepath.EvalSymlinks(path)
	if resolveErr != nil {
		return "", humane.Wrap(resolveErr, "The file "+path+" is a link to a file that doesn't exist.", "Create the file it points to, or remove the link, then run the command again.")
	}

	return target, nil
}

// read returns the content and the mode of a file. A file that doesn't
// exist has no content and the mode 0.
func read(path string) ([]byte, fs.FileMode, humane.Error) {
	content, readErr := os.ReadFile(path) //nolint:gosec // The path is the client's own configuration file.
	if errors.Is(readErr, fs.ErrNotExist) {
		return nil, 0, nil
	}

	if readErr != nil {
		return nil, 0, humane.Wrap(readErr, "The file "+path+" can't be read.", "Check its permissions.")
	}

	info, statErr := os.Stat(path)
	if statErr != nil {
		return nil, 0, humane.Wrap(statErr, "The file "+path+" can't be read.", "Check its permissions.")
	}

	return content, info.Mode().Perm(), nil
}

// replace writes a file. It writes beside the file and renames, so that a
// program reading it never sees half of it, and a failure leaves the file
// as it was.
func replace(path string, content []byte, mode fs.FileMode) humane.Error {
	directory := filepath.Dir(path)
	if mkdirErr := os.MkdirAll(directory, 0o700); mkdirErr != nil {
		return humane.Wrap(mkdirErr, "The directory "+directory+" can't be created.", "Check the permissions of your home directory.")
	}

	temporary, createErr := os.CreateTemp(directory, "."+filepath.Base(path)+".aigw-*")
	if createErr != nil {
		return humane.Wrap(createErr, "The directory "+directory+" can't be written to.", byHand, "Or check the permissions of the directory.")
	}

	defer func() { _ = os.Remove(temporary.Name()) }()

	_, writeErr := temporary.Write(content)
	writeErr = errors.Join(writeErr, temporary.Chmod(mode), temporary.Sync(), temporary.Close())

	if writeErr == nil {
		writeErr = os.Rename(temporary.Name(), path)
	}

	if writeErr != nil {
		return humane.Wrap(writeErr, "The file "+path+" can't be written.", byHand, "Or check the permissions of the directory.")
	}

	return nil
}

// blank reports whether a file holds nothing a program would miss.
func blank(content []byte) bool {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(content, []byte(byteOrderMark)))

	return len(trimmed) == 0 || string(trimmed) == "{}"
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

	return replace(machine.State, append(content, '\n'), privateMode)
}
