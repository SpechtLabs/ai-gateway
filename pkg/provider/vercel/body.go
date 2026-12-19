package vercel

import (
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// steer removes what a client could use to choose other models, providers or
// keys at Vercel, and demands zero data retention if the call needs it. A
// list of fallback models there would get past the access rules, the prices
// and the retention gate. The options for single providers stay.
//
// The fields are the same in all three formats. With zeroDataRetention,
// Vercel uses only providers that keep nothing, and answers with an error if
// there is none.
//
// https://vercel.com/docs/ai-gateway/security-and-compliance/zdr
func steer(body []byte, zeroRetention bool) ([]byte, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	inner := []byte("{}")

	options := object.Get("providerOptions")
	if options.Exists() {
		if !options.IsObject() {
			return nil, humane.New("The field `providerOptions` is not an object.", "Send an object or leave the field out.")
		}

		inner = []byte(options.Raw)
	}

	nested, nestedErr := scan.Parse(inner)
	if nestedErr != nil {
		return nil, nestedErr
	}

	var changes []scan.Change

	switch {
	case zeroRetention:
		changes = append(changes, scan.Change{
			Name: "providerOptions",
			Raw:  string(nested.Edit(scan.Change{Name: "gateway", Raw: `{"zeroDataRetention":true}`})),
		})
	case nested.Get("gateway").Exists():
		changes = append(changes, scan.Change{Name: "providerOptions", Raw: string(nested.Edit(scan.Change{Name: "gateway"}))})
	}

	if object.Get("models").Exists() {
		changes = append(changes, scan.Change{Name: "models"})
	}

	if len(changes) == 0 {
		return body, nil
	}

	return object.Edit(changes...), nil
}
