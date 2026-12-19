package scan

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
)

// manyBrackets is more than any client sends, and few enough for recursion.
const manyBrackets = 100_000

// Valid reports whether content is JSON. Use it for everything that comes
// from outside instead of gjson.ValidBytes, which is fast but calls itself
// for every level: 32 MB of brackets overflow the stack, and that ends the
// whole process. encoding/json stops at 10,000 levels.
func Valid(content []byte) bool {
	if bytes.Count(content, []byte("["))+bytes.Count(content, []byte("{")) > manyBrackets {
		return json.Valid(content)
	}

	return gjson.ValidBytes(content)
}
