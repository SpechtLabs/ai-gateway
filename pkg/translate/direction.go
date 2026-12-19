package translate

import (
	"fmt"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// check refuses pairs that can't or shouldn't be converted. Requests that
// already have the right format are forwarded byte for byte.
func (direction Direction) check() humane.Error {
	formats := []protocol.Format{protocol.FormatMessages, protocol.FormatResponses, protocol.FormatChat}

	for _, format := range []protocol.Format{direction.Client, direction.Upstream} {
		if !slices.Contains(formats, format) {
			return unknownFormat(format)
		}
	}

	if direction.Client == direction.Upstream {
		return humane.New(fmt.Sprintf("The format %q does not need a translation.", direction.Client), "Forward the original bytes.")
	}

	return nil
}

func unknownFormat(format protocol.Format) humane.Error {
	return humane.New(fmt.Sprintf("The format %q can't be translated.", format),
		"Choose a model that supports your client's API format directly.")
}
