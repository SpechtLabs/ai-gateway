package login_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

// locked is a keychain that is there and doesn't open.
type locked struct{}

func (locked) Get(string, string) (string, error) { return "", errors.New("the keychain is locked") }
func (locked) Set(string, string, string) error   { return errors.New("the keychain is locked") }
func (locked) Delete(string, string) error        { return errors.New("the keychain is locked") }

func never() bool  { return false }
func always() bool { return true }

// A session goes to the keychain where there is one, and to a file that
// only its owner can read where there is none.
func TestWhereTheSessionIsKept(t *testing.T) {
	t.Parallel()

	session := &login.Session{Token: "t", RefreshToken: "r", Gateway: "https://gateway.example.com", Expiry: time.Unix(4102444800, 0)}

	cases := []struct {
		name     string
		missing  func() bool
		withFile bool
		// inFile is whether the session ends up in the file.
		inFile bool
	}{
		{name: "a keychain, and a file to fall back on", missing: never, withFile: true},
		{name: "no keychain, and a file to fall back on", missing: always, withFile: true, inFile: true},
		{name: "no file named: the keychain is all there is", missing: always},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			memory := &keychain{}
			path := filepath.Join(t.TempDir(), "state", "aigw", "session.json")

			options := []login.StoreOption{login.WithKeychain(memory), login.WithKeychainProbe(tc.missing)}
			if tc.withFile {
				options = append(options, login.WithSessionFile(path))
			}

			store := login.NewStore(t.TempDir(), options...)

			if saveErr := store.Save(session); saveErr != nil {
				t.Fatal(saveErr)
			}

			used, inFile := store.File()
			if inFile != tc.inFile || (inFile && used != path) {
				t.Errorf("File() = %q, %t, want in the file: %t", used, inFile, tc.inFile)
			}

			details, statErr := os.Stat(path)
			if (statErr == nil) != tc.inFile {
				t.Fatalf("the file exists: %t, want %t", statErr == nil, tc.inFile)
			}

			if _, getErr := memory.Get("aigw", "session"); (getErr == nil) == tc.inFile {
				t.Errorf("the keychain holds the session: %t, want %t", getErr == nil, !tc.inFile)
			}

			if tc.inFile {
				if mode := details.Mode().Perm(); mode != 0o600 {
					t.Errorf("the mode of the file = %o, want 600", mode)
				}

				if directory, _ := os.Stat(filepath.Dir(path)); directory.Mode().Perm() != 0o700 {
					t.Errorf("the mode of the directory = %o, want 700", directory.Mode().Perm())
				}
			}

			// A second store, as the next `aigw token` is, finds the session.
			again := login.NewStore(t.TempDir(), options...)

			gateway, _, addressErr := again.Addresses()
			if addressErr != nil || gateway != session.Gateway {
				t.Errorf("Addresses() = %q, %v", gateway, addressErr)
			}

			if deleteErr := again.Delete(); deleteErr != nil {
				t.Fatal(deleteErr)
			}

			if _, statErr := os.Stat(path); statErr == nil {
				t.Error("the file is still there after the sign-out")
			}

			if _, _, addressErr := again.Addresses(); addressErr == nil || addressErr.Error() != "You are not signed in." {
				t.Errorf("after the sign-out: %v", addressErr)
			}
		})
	}
}

// The long session of a large issuer fits into the file as well.
func TestLongSessionInFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "session.json")
	store := login.NewStore(t.TempDir(), login.WithKeychainProbe(always), login.WithSessionFile(path))

	long := &login.Session{Token: strings.Repeat("t", 6000), RefreshToken: strings.Repeat("r", 3000), Gateway: "https://gateway.example.com"}
	if saveErr := store.Save(long); saveErr != nil {
		t.Fatal(saveErr)
	}

	short := &login.Session{Token: "t", Gateway: "https://other.example.com"}
	if saveErr := store.Save(short); saveErr != nil {
		t.Fatal(saveErr)
	}

	content, _ := os.ReadFile(path)
	if strings.Contains(string(content), "session.1") {
		t.Errorf("parts of the longer session are left in the file: %d bytes", len(content))
	}

	if gateway, _, _ := store.Addresses(); gateway != short.Gateway {
		t.Errorf("gateway = %q", gateway)
	}
}

// A file left from the time before the machine had a keychain goes at the
// sign-out, although the keychain is in use.
func TestSignOutRemovesAnOldFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "session.json")
	if writeErr := os.WriteFile(path, []byte(`{"session":"{}"}`), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	store := login.NewStore(t.TempDir(), login.WithKeychain(&keychain{}), login.WithKeychainProbe(never), login.WithSessionFile(path))

	if _, _, addressErr := store.Addresses(); addressErr == nil {
		t.Error("the file was read although the machine has a keychain")
	}

	if deleteErr := store.Delete(); deleteErr != nil {
		t.Fatal(deleteErr)
	}

	if _, statErr := os.Stat(path); statErr == nil {
		t.Error("the old file is still there")
	}
}

// What a person reads when there is no session to hand out.
func TestNoSession(t *testing.T) {
	t.Parallel()

	open := filepath.Join(t.TempDir(), "open.json")
	if writeErr := os.WriteFile(open, []byte(`{"session":"{}"}`), 0o644); writeErr != nil {
		t.Fatal(writeErr)
	}

	damaged := filepath.Join(t.TempDir(), "damaged.json")
	if writeErr := os.WriteFile(damaged, []byte(`{"session":`), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	cases := []struct {
		name    string
		options []login.StoreOption
		want    string
		advice  string
		// cause is whether the error carries one. A person who never
		// signed in gets none.
		cause bool
	}{
		{name: "never signed in", options: []login.StoreOption{login.WithKeychain(&keychain{})},
			want: "You are not signed in.", advice: "aigw login https://ai.example.com"},
		{name: "never signed in, on a machine without a keychain", options: []login.StoreOption{login.WithKeychainProbe(always), login.WithSessionFile(filepath.Join(t.TempDir(), "none.json"))},
			want: "You are not signed in.", advice: "aigw login https://ai.example.com"},
		{name: "a keychain that stays closed", options: []login.StoreOption{login.WithKeychain(locked{})},
			want: "The keychain of this machine didn't hand out your session.", advice: "Unlock the keychain", cause: true},
		{name: "a file others can read", options: []login.StoreOption{login.WithKeychainProbe(always), login.WithSessionFile(open)},
			want: "can be read by other users of this machine", advice: "aigw login"},
		{name: "a damaged file", options: []login.StoreOption{login.WithKeychainProbe(always), login.WithSessionFile(damaged)},
			want: "is damaged.", advice: "aigw login", cause: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, freshErr := login.NewStore(t.TempDir(), tc.options...).Fresh(t.Context())
			if freshErr == nil {
				t.Fatal("a token was handed out")
			}

			if !strings.Contains(freshErr.Error(), tc.want) {
				t.Errorf("the problem = %q, want %q", freshErr.Error(), tc.want)
			}

			if advice := strings.Join(freshErr.Advice(), " "); !strings.Contains(advice, tc.advice) {
				t.Errorf("the advice = %q, want %q in it", advice, tc.advice)
			}

			if (freshErr.Cause() != nil) != tc.cause {
				t.Errorf("the cause = %v, want one: %t", freshErr.Cause(), tc.cause)
			}
		})
	}
}
