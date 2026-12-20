// Package schema brings the tables of a database up to date from numbered SQL
// files, and tells how far a database is.
//
//	schema.go   reads the files
//	split.go    cuts a file into statements
//	run.go      applies what is missing, one migration at a time
//	status.go   what ran, what is missing, and what is still being built
//	indexes.go  builds indexes of partitioned tables without holding up writes
//
// The migrations only go forward. During a rollout the previous release runs
// on the new tables, so a migration may add things, and only removes what
// the previous release doesn't use anymore. A file that was released never
// changes again: its checksum is stored with the database.
package schema

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// noTransaction in the first comment of a file makes its statements run one
// by one. `CREATE INDEX CONCURRENTLY` needs that.
const noTransaction = "-- aigw:no-transaction"

// fileName is such as `0002_add_something.sql`.
var fileName = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

// Migration is one file.
type Migration struct {
	// Version is the number in front of the name. Versions start at 1 and
	// leave no gaps.
	Version int `json:"version"`

	// Name is the name of the file.
	Name string `json:"name"`

	// Checksum is the SHA-256 of the file.
	Checksum string `json:"checksum"`

	// Script is the SQL.
	Script string `json:"-"`

	// Transaction is false for a file that asks to run outside of one.
	Transaction bool `json:"transaction"`
}

// Load reads the migrations of a directory, in order.
func Load(files fs.FS, directory string) ([]Migration, humane.Error) {
	entries, listErr := fs.ReadDir(files, directory)
	if listErr != nil {
		return nil, humane.Wrap(listErr, "The migrations are missing from the binary.", "Build it again.")
	}

	found := make([]Migration, 0, len(entries))

	for _, entry := range entries { // fs.ReadDir sorts them.
		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}

		next, readErr := read(files, directory, entry.Name())
		if readErr != nil {
			return nil, readErr
		}

		if next.Version != len(found)+1 {
			return nil, humane.New(fmt.Sprintf("The migration %q has the number %d, and %d comes next.", next.Name, next.Version, len(found)+1),
				"Number the migrations from 0001 without a gap, and give two branches that both added one different numbers.")
		}

		found = append(found, next)
	}

	if len(found) == 0 {
		return nil, humane.New("The binary contains no migrations.", "Build it again.")
	}

	return found, nil
}

func read(files fs.FS, directory, name string) (Migration, humane.Error) {
	parts := fileName.FindStringSubmatch(name)
	if parts == nil {
		return Migration{}, humane.New(fmt.Sprintf("The migration %q has no usable name.", name), "Name it such as `0002_add_something.sql`.")
	}

	script, readErr := fs.ReadFile(files, directory+"/"+name)
	if readErr != nil {
		return Migration{}, humane.Wrap(readErr, fmt.Sprintf("The migration %q can't be read.", name), "Build the binary again.")
	}

	version, _ := strconv.Atoi(parts[1]) // Four digits always parse.
	checksum := sha256.Sum256(script)

	return Migration{
		Version: version, Name: name, Checksum: hex.EncodeToString(checksum[:]), Script: string(script),
		Transaction: !strings.Contains(header(string(script)), noTransaction),
	}, nil
}

// header returns the comment lines a file starts with.
func header(script string) string {
	var lines []string

	for line := range strings.SplitSeq(script, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "--") {
			break
		}

		lines = append(lines, line)
	}

	return strings.Join(lines, "\n")
}
