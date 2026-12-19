package seal_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
)

func key(id string, fill byte) keyring.Key {
	return keyring.Key{ID: id, Secret: bytes.Repeat([]byte{fill}, keyring.KeySize)}
}

func sealerWith(active string, keys ...keyring.Key) *seal.Sealer {
	return seal.New(keyring.New(active, keys))
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	sealer := sealerWith("2026-12", key("2026-12", 1))
	binaryValue := bytes.Repeat([]byte{0xfb, 0xff, 0x01, 0x80}, 100)

	cases := []struct {
		name    string
		payload string
		summary string
	}{
		{name: "plain text", payload: "not base64 at all!"},
		{name: "empty", payload: ""},
		{name: "standard base64", payload: base64.StdEncoding.EncodeToString(binaryValue[:301])},
		{name: "url base64", payload: base64.URLEncoding.EncodeToString(binaryValue[:301])},
		{name: "unpadded", payload: base64.RawStdEncoding.EncodeToString(binaryValue[:301])},
		{name: "unpadded url", payload: base64.RawURLEncoding.EncodeToString(binaryValue[:301])},
		{name: "base64 with stray bits", payload: "QUJDRB=="},
		{name: "base64 with a line break", payload: "QUJD\nREVG"},
		{name: "gateway marker", payload: "aigw.gpt.v1:gAAAAABo"},
		{name: "compaction", payload: "gAAAAABo", summary: "We fixed \"the\" parser.\nNext: tests."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			want := seal.Content{
				Origin: envelope.Origin{Upstream: "bedrock", Region: "us-east-1", Model: "gpt-6-1-sol", Boundary: "b"},
				UserID: "corp:eva", Payload: tc.payload, Summary: tc.summary,
			}

			value, sealErr := sealer.Seal(want)
			if sealErr != nil {
				t.Fatal(sealErr)
			}

			if !seal.IsSealed(value) || !strings.HasPrefix(value, "aigw.sealed.v1.2026-12.") {
				t.Errorf("value starts with %q", value[:min(len(value), 30)])
			}

			if strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") != "" {
				t.Error("value contains characters that need escaping somewhere")
			}

			got, openErr := sealer.Open(value, "corp:eva")
			if openErr != nil {
				t.Fatal(openErr)
			}

			if got != want {
				t.Errorf("Open = %+v, want %+v", got, want)
			}
		})
	}
}

func TestSizeStaysCloseToThePayload(t *testing.T) {
	t.Parallel()

	payload := base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{0x80, 1, 2}, 5000))

	value, sealErr := sealerWith("k", key("k", 1)).Seal(seal.Content{UserID: "corp:eva", Payload: payload})
	if sealErr != nil {
		t.Fatal(sealErr)
	}

	if len(value) > len(payload)+300 {
		t.Errorf("a payload of %d bytes became %d bytes", len(payload), len(value))
	}
}

func TestOpenTellsProblemsApart(t *testing.T) {
	t.Parallel()

	old := sealerWith("old", key("old", 1))
	current := sealerWith("new", key("old", 1), key("new", 2))

	value, sealErr := old.Seal(seal.Content{UserID: "corp:eva", Payload: "secret-payload"})
	if sealErr != nil {
		t.Fatal(sealErr)
	}

	if _, openErr := current.Open(value, "corp:eva"); openErr != nil {
		t.Fatalf("the old key can't be read after a rotation: %v", openErr)
	}

	flipped := []byte(value)
	flipped[len(flipped)-20] ^= 1

	cases := []struct {
		name   string
		sealer *seal.Sealer
		value  string
		user   string
		check  func(problem error) bool
	}{
		{name: "another user", sealer: current, value: value, user: "corp:max", check: isUser},
		{name: "no user", sealer: current, value: value, check: isUser},
		{name: "unknown key", sealer: sealerWith("new", key("new", 2)), value: value, user: "corp:eva", check: isUnknownKey},
		{name: "another key under the same ID", sealer: sealerWith("old", key("old", 3)), value: value, user: "corp:eva", check: isDamaged},
		{name: "changed key ID", sealer: sealerWith("new", key("old", 1), key("new", 1)), value: strings.Replace(value, ".old.", ".new.", 1), user: "corp:eva", check: isDamaged},
		{name: "changed", sealer: current, value: string(flipped), user: "corp:eva", check: isDamaged},
		{name: "cut", sealer: current, value: value[:len(value)-5], user: "corp:eva", check: isDamaged},
		{name: "prefix only", sealer: current, value: seal.Prefix, user: "corp:eva", check: isDamaged},
		{name: "no content", sealer: current, value: seal.Prefix + "old.", user: "corp:eva", check: isDamaged},
		{name: "native", sealer: current, value: "gAAAAABo", user: "corp:eva", check: isForeign(false)},
		{name: "empty", sealer: current, user: "corp:eva", check: isForeign(false)},
		{name: "LiteLLM", sealer: current, value: "litellm_enc:abc", user: "corp:eva", check: isForeign(true)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			content, openErr := tc.sealer.Open(tc.value, tc.user)
			if openErr == nil || !tc.check(openErr) {
				t.Fatalf("Open = %T %v", openErr, openErr)
			}

			if content != (seal.Content{}) {
				t.Error("a failed Open returned content")
			}

			if strings.Contains(openErr.Display(), "corp:") {
				t.Errorf("the error names a user: %s", openErr.Display())
			}
		})
	}
}

func TestSealWithoutKey(t *testing.T) {
	t.Parallel()

	if value, sealErr := sealerWith("k").Seal(seal.Content{Payload: "x"}); sealErr == nil || value != "" {
		t.Errorf("Seal = %q, %v", value, sealErr)
	}
}

func FuzzOpen(f *testing.F) {
	sealer := sealerWith("k", key("k", 1))

	// Every fuzzing process runs this function again, so the value is fixed.
	// It also has to stay readable: clients keep such values for weeks.
	const value = "aigw.sealed.v1.k.K9LmN1OFtO_viXtA3qcUllm_EdzfxjqF7WSVV6C5WFrH7Qg8vvAvhdZWv_euyho96wCG-hqNQf0Hsvvv_D-7ho8TLxKlkONq2TQ4BF6N7BZjMwnnU6S-rzXpAa1mgb8"

	if content, openErr := sealer.Open(value, "u"); openErr != nil || content.Payload != "gAAA" {
		f.Fatalf("Open = %+v, %v", content, openErr)
	}

	f.Add(value)
	f.Add("litellm_enc:x")
	f.Add(seal.Prefix + "k.AAAA")

	f.Fuzz(func(t *testing.T, changed string) {
		content, openErr := sealer.Open(changed, "u")
		if openErr == nil && changed != value && content.Payload == "gAAA" {
			// Nobody can produce a second valid value without the key.
			t.Errorf("%q opened", changed)
		}
	})
}

func FuzzRoundTrip(f *testing.F) {
	sealer := sealerWith("k", key("k", 1))

	f.Add("gAAAAABo", "summary")
	f.Add("QUJDRB==", "")
	f.Add("\xff\x00", "")

	f.Fuzz(func(t *testing.T, payload, summary string) {
		value, sealErr := sealer.Seal(seal.Content{UserID: "u", Payload: payload, Summary: summary})
		if sealErr != nil {
			t.Fatal(sealErr)
		}

		content, openErr := sealer.Open(value, "u")
		if openErr != nil || content.Payload != payload {
			t.Errorf("Open = %q, %v, want %q", content.Payload, openErr, payload)
		}
	})
}

func isUser(problem error) bool {
	_, matches := errors.AsType[*seal.UserError](problem)

	return matches
}

func isUnknownKey(problem error) bool {
	unknown, matches := errors.AsType[*seal.UnknownKeyError](problem)

	return matches && unknown.KeyID == "old"
}

func isDamaged(problem error) bool {
	_, matches := errors.AsType[*seal.DamagedError](problem)

	return matches
}

func isForeign(litellm bool) func(problem error) bool {
	return func(problem error) bool {
		foreign, matches := errors.AsType[*seal.ForeignError](problem)

		return matches && foreign.LiteLLM == litellm
	}
}
