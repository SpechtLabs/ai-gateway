package secret

import (
	"bytes"
	"slices"
	"strings"
)

const (
	// minimumLength is shorter than any secret with its anchor.
	minimumLength = 12

	// maxKeyLength bounds a private key. RSA with 16,384 bits has 13 KB.
	maxKeyLength = 16 << 10

	// maxAddressLength bounds the search for the end of a login in a URL.
	maxAddressLength = 512

	// accountContext is how far before a private key the rest of a service
	// account file is expected.
	accountContext = 1 << 10
)

// detector finds one kind of secret.
type detector struct {
	name    string
	anchors []anchor

	// limited marks a detector whose anchor is common in ordinary text.
	limited bool

	// match gets the position of the anchor and the one behind it. It
	// returns the secret, or an end that isn't behind the start.
	match func(text []byte, start, after int) (from, end int)
}

// anchor is a fixed text. The two bytes at the offset are looked up first,
// so the rarest pair makes the search fastest.
type anchor struct {
	text   string
	offset int
}

// charset is a set of ASCII characters.
type charset [2]uint64

func newCharset(chars string) charset {
	var set charset
	for _, char := range []byte(chars) {
		set[char>>6] |= 1 << (char & 63)
	}

	return set
}

func (set charset) has(char byte) bool {
	return char < 128 && set[char>>6]&(1<<(char&63)) != 0
}

// run returns the end of the characters from a position on that are in the
// set.
func (set charset) run(text []byte, position int) int {
	for position < len(text) && set.has(text[position]) {
		position++
	}

	return position
}

const (
	upper  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	lower  = "abcdefghijklmnopqrstuvwxyz"
	digits = "0123456789"
	alnum  = upper + lower + digits
)

// detectors returns all detectors. The names are part of policies,
// placeholders and reports, so they never change.
func detectors() []detector {
	word := newCharset(alnum)
	token := newCharset(alnum + "_-")
	dotted := newCharset(alnum + "_-.")
	base64 := newCharset(alnum + "+/")

	return []detector{
		{
			name: "aws-key", anchors: []anchor{{"AKIA", 1}, {"ASIA", 1}},
			match: awsKey(newCharset(upper + "234567")),
		},
		{
			name:    "aws-secret-key",
			anchors: []anchor{{"aws_secret_access_key", 1}, {"AWS_SECRET_ACCESS_KEY", 1}, {"SecretAccessKey", 5}, {"secretAccessKey", 5}},
			match:   assigned(base64, 40, 40),
		},
		{name: "private-key", anchors: []anchor{{"-----BEGIN ", 4}}, match: privateKey(base64, false)},
		{name: "gcp-service-account", anchors: []anchor{{"-----BEGIN ", 4}}, match: privateKey(base64, true)},
		{name: "google-api-key", anchors: []anchor{{"AIza", 1}}, match: prefixed(token, 35, 35)},
		{
			// Since 2026 installation tokens, ghs_, hold a JWT with dots.
			// https://github.blog/changelog/2026-04-24-notice-about-upcoming-new-format-for-github-app-installation-tokens/
			name:    "github-token",
			anchors: []anchor{{"ghp_", 0}, {"gho_", 0}, {"ghu_", 0}, {"ghs_", 0}, {"ghr_", 0}, {"github_pat_", 5}},
			match:   prefixed(dotted, 36, 4096),
		},
		{name: "gitlab-token", anchors: []anchor{{"glpat-", 0}, {"gldt-", 0}, {"glrt-", 0}}, match: prefixed(dotted, 20, 512)},
		{
			name:    "slack-token",
			anchors: []anchor{{"xoxb-", 0}, {"xoxp-", 0}, {"xoxa-", 0}, {"xoxr-", 0}, {"xoxs-", 0}, {"xoxe-", 0}, {"xapp-", 3}},
			match:   prefixed(token, 20, 512),
		},
		{name: "slack-webhook", anchors: []anchor{{"hooks.slack.com/services/", 10}}, match: prefixed(newCharset(alnum+"/"), 30, 128)},
		{name: "stripe-key", anchors: []anchor{{"sk_live_", 1}, {"rk_live_", 1}}, match: prefixed(word, 20, 256)},
		{
			name:    "openai-key",
			anchors: []anchor{{"sk-proj-", 1}, {"sk-svcacct-", 1}, {"sk-admin-", 1}},
			match:   prefixed(token, 40, 512),
		},
		{name: "openai-key", anchors: []anchor{{"T3BlbkFJ", 1}}, match: oldOpenAIKey(token)},
		{name: "anthropic-key", anchors: []anchor{{"sk-ant-", 1}}, match: prefixed(token, 40, 512)},
		{
			// https://vercel.com/changelog/new-token-formats-and-secret-scanning
			name:    "vercel-token",
			anchors: []anchor{{"vcp_", 0}, {"vci_", 0}, {"vca_", 0}, {"vcr_", 0}, {"vck_", 0}},
			match:   prefixed(token, 24, 256),
		},
		{name: "npm-token", anchors: []anchor{{"npm_", 2}}, match: prefixed(word, 36, 36)},
		{name: "pypi-token", anchors: []anchor{{"pypi-AgE", 3}}, match: prefixed(token, 50, 1024)},
		{name: "azure-storage-key", anchors: []anchor{{"AccountKey=", 6}}, match: azureKey(base64)},
		{name: "jwt", anchors: []anchor{{"eyJ", 1}}, match: webToken(token)},
		{name: "connection-string", anchors: []anchor{{"://", 0}}, limited: true, match: login},
	}
}

// prefixed matches an anchor and a number of characters behind it.
func prefixed(set charset, least, most int) func(text []byte, start, after int) (int, int) {
	return func(text []byte, start, after int) (int, int) {
		end := set.run(text, after)

		// A full stop or a dash behind a token belongs to the sentence.
		for end > after && (text[end-1] == '.' || text[end-1] == '-') {
			end--
		}

		if !beginsWord(text, start) || end-after < least || end-after > most || repetitive(text[after:end]) {
			return 0, 0
		}

		return start, end
	}
}

// repetitive reports whether a token is made of a few characters only, as
// in examples such as `ghp_xxxxxxxx`.
func repetitive(token []byte) bool {
	var seen charset

	different := 0

	for _, char := range token {
		if !seen.has(char) {
			seen[char>>6] |= 1 << (char & 63)
			different++
		}
	}

	return different < 6
}

// awsKey matches an access key ID, except the one from Amazon's docs.
func awsKey(set charset) func(text []byte, start, after int) (int, int) {
	const length = 16

	return func(text []byte, start, after int) (int, int) {
		end := set.run(text, after)
		if end-after != length || !beginsWord(text, start) || !endsWord(text, end) || bytes.HasSuffix(text[:end], []byte("EXAMPLE")) {
			return 0, 0
		}

		return start, end
	}
}

// assigned matches the value that a name is set to, in any notation:
// `NAME=value`, `"name": "value"` or either of them inside a JSON string.
func assigned(set charset, least, most int) func(text []byte, start, after int) (int, int) {
	between := newCharset(" =:\"'\\")

	return func(text []byte, _, after int) (int, int) {
		from := between.run(text, after)
		end := set.run(text, from)

		if from == after || end-from < least || end-from > most || repetitive(text[from:end]) || bytes.HasSuffix(text[:end], []byte("EXAMPLEKEY")) {
			return 0, 0
		}

		return from, end
	}
}

// privateKey matches a block from BEGIN to END. A key in a Google service
// account file is reported as that instead, because it also says which
// account to repair.
func privateKey(base64 charset, account bool) func(text []byte, start, after int) (int, int) {
	return func(text []byte, start, after int) (int, int) {
		header := text[after:min(len(text), after+64)]

		headerEnd := bytes.Index(header, []byte("-----"))
		if headerEnd < 0 || !bytes.HasSuffix(header[:headerEnd], []byte("PRIVATE KEY")) && !bytes.HasSuffix(header[:headerEnd], []byte("PRIVATE KEY BLOCK")) {
			return 0, 0
		}

		before := text[max(0, start-accountContext):start]
		if account != bytes.Contains(before, []byte("private_key_id")) {
			return 0, 0
		}

		from := after + headerEnd + len("-----")

		length := keyLength(base64, text[from:min(len(text), from+maxKeyLength)])
		if length == 0 {
			return 0, 0
		}

		return start, from + length
	}
}

// keyLength returns the length of a key behind its header, with the footer,
// or 0 if there is none, as in code that only mentions the header.
func keyLength(base64 charset, rest []byte) int {
	const leastKey = 40

	end := bytes.Index(rest, []byte("-----END "))
	complete := end >= 0

	if !complete {
		// Cut off: what is there ends with the last character of a key.
		end = cutKey(base64, rest)
	}

	letters := 0

	for _, char := range rest[:end] {
		if base64.has(char) {
			letters++
		}
	}

	switch {
	case letters < leastKey:
		return 0
	case !complete:
		return end
	}

	const longestFooter = 80

	footer := rest[end:min(len(rest), end+longestFooter)]
	for _, last := range []string{"KEY-----", "BLOCK-----"} {
		if position := bytes.Index(footer, []byte(last)); position >= 0 {
			return end + position + len(last)
		}
	}

	return end
}

// cutKey returns the length of a key without a footer.
func cutKey(base64 charset, rest []byte) int {
	end := 0
	for end < len(rest) && (base64.has(rest[end]) || strings.IndexByte("=\\\r\n ", rest[end]) >= 0) {
		end++
	}

	// A backslash here belongs to the character behind it.
	for end > 0 && rest[end-1] == '\\' {
		end--
	}

	return end
}

// oldOpenAIKey matches keys without a kind in their prefix. OpenAI's keys
// have this text in the middle.
func oldOpenAIKey(token charset) func(text []byte, start, after int) (int, int) {
	const longest = 200

	return func(text []byte, start, after int) (int, int) {
		from := start
		for from > 0 && start-from < longest && token.has(text[from-1]) {
			from--
		}

		// The run can begin with a line break that is written as \n.
		key := bytes.Index(text[from:start], []byte("sk-"))
		if key < 0 || !beginsWord(text, from+key) {
			return 0, 0
		}

		end := token.run(text, after)
		if end-after < 20 {
			return 0, 0
		}

		return from + key, end
	}
}

// azureKey matches the 64 bytes of a storage key in a connection string.
func azureKey(base64 charset) func(text []byte, start, after int) (int, int) {
	const length = 86

	return func(text []byte, _, after int) (int, int) {
		end := base64.run(text, after)
		if end-after != length || !bytes.HasPrefix(text[end:], []byte("==")) {
			return 0, 0
		}

		return after, end + len("==")
	}
}

// webToken matches a signed JWT: two JSON objects and a signature.
func webToken(token charset) func(text []byte, start, after int) (int, int) {
	const leastPart, leastSignature = 10, 20

	return func(text []byte, start, after int) (int, int) {
		head := token.run(text, after)
		if head-after < leastPart || !bytes.HasPrefix(text[head:], []byte(".eyJ")) || !beginsWord(text, start) {
			return 0, 0
		}

		claims := token.run(text, head+1)
		if claims-head < leastPart || claims >= len(text) || text[claims] != '.' {
			return 0, 0
		}

		end := token.run(text, claims+1)
		if end-claims <= leastSignature {
			return 0, 0
		}

		return start, end
	}
}

// login matches the password in `scheme://user:password@host`.
//
// Passwords from examples and those for the own machine are left out.
// Otherwise nearly every repository with a database would report some.
func login(text []byte, _, after int) (int, int) {
	const shortest = 4

	rest := text[after:min(len(text), after+maxAddressLength)]

	// Anything that can't be in an address ends it, and so does a template
	// such as ${PASSWORD}.
	end := bytes.IndexAny(rest, "@/?# \t\r\n\"'`\\<>{}$()[],;")
	if end < 0 || rest[end] != '@' {
		return 0, 0
	}

	user, password, found := bytes.Cut(rest[:end], []byte(":"))
	if !found || len(password) < shortest || bytes.EqualFold(user, password) || isExample(string(password)) || isLocal(rest[end+1:]) {
		return 0, 0
	}

	return after + len(user) + 1, after + end
}

// isExample reports whether a password is one that people write in docs.
func isExample(password string) bool {
	known := []string{
		"password", "passwd", "pass", "pwd", "secret", "example", "changeme", "change-me", "your-password",
		"yourpassword", "my-password", "mypassword", "admin", "root", "test", "token", "user", "redacted",
	}

	return slices.Contains(known, strings.ToLower(password)) || strings.Trim(password, "*") == "" || strings.Trim(strings.ToLower(password), "x") == ""
}

// isLocal reports whether a host is the own machine.
func isLocal(host []byte) bool {
	for _, name := range []string{"localhost", "127.0.0.1", "[::1]", "host.docker.internal"} {
		if bytes.HasPrefix(host, []byte(name)) {
			return true
		}
	}

	return false
}

// beginsWord reports whether a position is the start of a word. In JSON the
// letter of an escape such as \n can be in front of it.
func beginsWord(text []byte, position int) bool {
	if position == 0 || !isLetterOrDigit(text[position-1]) {
		return true
	}

	if position >= 2 && text[position-2] == '\\' {
		return true
	}

	return position >= 6 && text[position-6] == '\\' && text[position-5] == 'u'
}

func endsWord(text []byte, position int) bool {
	return position >= len(text) || !isLetterOrDigit(text[position])
}

func isLetterOrDigit(char byte) bool {
	letter := (char|0x20) >= 'a' && (char|0x20) <= 'z'

	return letter || (char >= '0' && char <= '9')
}
