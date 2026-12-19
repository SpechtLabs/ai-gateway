package keyring_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
)

func TestCheck(t *testing.T) {
	t.Parallel()

	good := bytes.Repeat([]byte{7}, keyring.KeySize)

	cases := []struct {
		name   string
		active string
		keys   []keyring.Key
		want   string
	}{
		{name: "one key", active: "a", keys: []keyring.Key{{ID: "a", Secret: good}}},
		{name: "rotation", active: "2026-12", keys: []keyring.Key{{ID: "2026-11", Secret: good}, {ID: "2026-12", Secret: good}}},
		{name: "no keys", active: "a", want: "not among the keys"},
		{name: "active is missing", active: "b", keys: []keyring.Key{{ID: "a", Secret: good}}, want: "not among the keys"},
		{name: "repeated", active: "a", keys: []keyring.Key{{ID: "a", Secret: good}, {ID: "a", Secret: good}}, want: "used twice"},
		{name: "too short", active: "a", keys: []keyring.Key{{ID: "a", Secret: good[:16]}}, want: "16 bytes"},
		{name: "dot in the ID", active: "a.b", keys: []keyring.Key{{ID: "a.b", Secret: good}}, want: "not usable"},
		{name: "no ID", keys: []keyring.Key{{Secret: good}}, want: "not usable"},
		{name: "long ID", keys: []keyring.Key{{ID: strings.Repeat("a", 65), Secret: good}}, want: "not usable"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ring := keyring.New(tc.active, tc.keys)
			checkErr := ring.Check()
			_, _, activeErr := ring.Active()

			if (checkErr == nil) != (tc.want == "") || (activeErr == nil) != (tc.want == "") {
				t.Fatalf("Check = %v, Active = %v, want %q", checkErr, activeErr, tc.want)
			}

			if checkErr != nil && !strings.Contains(checkErr.Error(), tc.want) {
				t.Errorf("Check = %q, want %q", checkErr, tc.want)
			}

			if checkErr != nil && strings.Contains(checkErr.Display(), string(good[:16])) {
				t.Error("the error contains the key")
			}
		})
	}
}
