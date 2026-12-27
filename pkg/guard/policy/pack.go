package policy

import (
	"archive/zip"
	"bytes"
	"fmt"
	"maps"
	"os"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Pack returns the policies of a directory as a zip file for Unpack. The
// same policies always give the same bytes, so the result only changes when
// a policy does. Tests and other files stay out. Nothing is compiled.
func Pack(directory string) ([]byte, humane.Error) {
	all, readErr := read(os.DirFS(directory))
	if readErr != nil {
		return nil, readErr
	}

	if len(all) == 0 {
		return nil, humane.New("There are no policies.", "Name the directory with the `.sigil` files.")
	}

	var packed bytes.Buffer

	archive := zip.NewWriter(&packed)

	for _, name := range slices.Sorted(maps.Keys(all)) {
		writer, createErr := archive.Create(name)
		if createErr != nil {
			return nil, newPackError(createErr, name)
		}

		if _, writeErr := writer.Write([]byte(all[name])); writeErr != nil {
			return nil, newPackError(writeErr, name)
		}
	}

	if closeErr := archive.Close(); closeErr != nil {
		return nil, newPackError(closeErr, directory)
	}

	return packed.Bytes(), nil
}

func newPackError(cause error, name string) humane.Error {
	return humane.Wrap(cause, fmt.Sprintf("The policies in %q can't be packed.", name), "Report this as a bug.")
}
