// Package session makes the session IDs that clients of the older protocol
// revisions get, so that every replica can check one without a table.
//
// An ID holds when it was issued, the revision that was agreed on, which
// requests for input the client can show and a random value, followed by a digest over those and the person and the
// server it was made for:
//
//	s2.<base64url of time, revision, input and random value>.<base64url of the digest>
//
// It grants nothing. Every request carries a token, and the token decides.
// The digest only keeps an ID with the person and server it was made for,
// so that nobody's calls end up in somebody else's session. For that it
// needs no key: whoever makes up an ID can only make one for themselves,
// which `initialize` gives them anyway.
package session

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

const (
	prefix = "s2."

	// Lifetime is how long an ID is accepted. After it the client gets a
	// 404, which the protocol defines as "start a new session".
	Lifetime = 24 * time.Hour

	randomSize = 16
	digestSize = 16
	headSize   = 8 + 1 + 1 + randomSize

	// knownInput are the kinds of input an ID can name.
	knownInput = rpc.InputForm | rpc.InputURL
)

// Session is what an ID says.
type Session struct {
	// ID is the ID itself.
	ID string

	// Version is the revision agreed on at `initialize`.
	Version string

	// Input is which requests for input the client said it can show.
	Input rpc.Input

	// IssuedAt is when that was.
	IssuedAt time.Time
}

// New returns an ID for the person and the server. Of the client it takes
// the revision, which is one of rpc.Legacy, and the input it can show.
func New(user, server string, client Session, now time.Time) Session {
	version, input := client.Version, client.Input

	head := make([]byte, headSize)
	binary.BigEndian.PutUint64(head, uint64(now.Unix())) //nolint:gosec // the time is after 1970
	head[8] = index(version)
	head[9] = byte(input & knownInput)

	// crypto/rand doesn't fail on the systems Go supports.
	_, _ = rand.Read(head[10:])

	encoding := base64.RawURLEncoding

	return Session{
		ID:      prefix + encoding.EncodeToString(head) + "." + encoding.EncodeToString(digest(head, user, server)),
		Version: rpc.Legacy()[head[8]], Input: rpc.Input(head[9]), IssuedAt: time.Unix(now.Unix(), 0),
	}
}

// index is where a revision is in rpc.Legacy. One the gateway doesn't know
// counts as the newest.
func index(version string) byte {
	for position, known := range rpc.Legacy() {
		if known == version {
			return byte(position)
		}
	}

	return 0
}

// Check reads an ID. It reports false for one that is malformed, too old,
// or made for another person or server.
func Check(id, user, server string, now time.Time) (Session, bool) {
	rest, isSession := strings.CutPrefix(id, prefix)
	if !isSession {
		return Session{}, false
	}

	headPart, digestPart, hasDigest := strings.Cut(rest, ".")
	head, headErr := base64.RawURLEncoding.DecodeString(headPart)
	sum, sumErr := base64.RawURLEncoding.DecodeString(digestPart)

	if !hasDigest || headErr != nil || sumErr != nil || len(head) != headSize || int(head[8]) >= len(rpc.Legacy()) || rpc.Input(head[9])&^knownInput != 0 {
		return Session{}, false
	}

	if subtle.ConstantTimeCompare(sum, digest(head, user, server)) != 1 {
		return Session{}, false
	}

	issued := time.Unix(int64(binary.BigEndian.Uint64(head)), 0) //nolint:gosec // checked against the clock below
	if age := now.Sub(issued); age > Lifetime || age < -time.Minute {
		return Session{}, false
	}

	return Session{ID: id, Version: rpc.Legacy()[head[8]], Input: rpc.Input(head[9]), IssuedAt: issued}, true
}

// digest binds the head to the person and the server. The lengths go in
// front, so that no two pairs of names give the same input.
func digest(head []byte, user, server string) []byte {
	hash := sha256.New()

	var size [8]byte

	for _, part := range []string{user, server} {
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		hash.Write(size[:])
		hash.Write([]byte(part))
	}

	hash.Write(head)

	return hash.Sum(nil)[:digestSize]
}
