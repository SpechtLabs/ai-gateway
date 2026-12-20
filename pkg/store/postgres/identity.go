package postgres

import (
	"crypto/sha256"
	"encoding/binary"
	"time"

	"github.com/google/uuid"
)

// storedID returns the ID of a request as the UUID Postgres keeps. The
// gateway makes UUIDs of version 7, and those stay as they are. Any other
// text, which only a test or a foreign program sends, becomes a UUID made of
// the request's time and a hash of the text: the same one every time, and in
// the partition of its day like all others. So no event is ever refused for
// its ID, which would hold up all events behind it.
func storedID(requestID string, startedAt time.Time) string {
	if parsed, parseErr := uuid.Parse(requestID); parseErr == nil {
		return parsed.String()
	}

	hash := sha256.Sum256([]byte(requestID))

	var made uuid.UUID

	// The first 48 bits are the time in milliseconds, as in version 7.
	binary.BigEndian.PutUint64(made[:8], uint64(max(startedAt.UnixMilli(), 0))<<16)
	copy(made[6:], hash[:10])

	made[6] = made[6]&0x0f | 0x70 // version 7
	made[8] = made[8]&0x3f | 0x80 // the variant of RFC 9562

	return made.String()
}

// hashID returns the first half of a hash as a UUID, which is the narrowest
// type Postgres has for it.
func hashID(hash [sha256.Size]byte) string {
	return uuid.UUID(hash[:16]).String()
}
