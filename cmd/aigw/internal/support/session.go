package support

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

// Sessions returns the place where `aigw login` keeps the session. Commands
// get it injected, so that tests never touch the keychain of whoever runs
// them.
type Sessions func() (*login.Store, humane.Error)

// SessionStore is the Sessions of the real program: the keychain of the
// operating system, and on a machine without one a file in the state
// directory of the person, `$XDG_STATE_HOME/aigw/session.json`.
func SessionStore() (*login.Store, humane.Error) {
	directory, directoryErr := os.UserCacheDir()
	if directoryErr != nil {
		return nil, humane.Wrap(directoryErr, "Your cache directory is unknown.", "Set HOME.")
	}

	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return nil, humane.Wrap(homeErr, "Your home directory is unknown.", "Set HOME.")
		}

		state = filepath.Join(home, ".local", "state")
	}

	return login.NewStore(directory, login.WithSessionFile(filepath.Join(state, "aigw", "session.json"))), nil
}

// Identity is what a token says about its owner. Nothing here is checked:
// the gateway verifies the token, this only reads it for display.
type Identity struct {
	// Name is the person's address or name, whichever the issuer put in.
	Name string

	// Expires is when the token ends. `aigw token` gets the next one.
	Expires time.Time
}

// Identify reads who a token belongs to. A token that is no JWT has no
// Identity.
func Identify(token string) Identity {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Identity{}
	}

	payload, decodeErr := base64.RawURLEncoding.DecodeString(parts[1])
	if decodeErr != nil {
		return Identity{}
	}

	var claims struct {
		Email     string `json:"email"`
		Username  string `json:"preferred_username"`
		Principal string `json:"upn"`
		Name      string `json:"name"`
		Subject   string `json:"sub"`
		Expiry    int64  `json:"exp"`
	}

	if parseErr := json.Unmarshal(payload, &claims); parseErr != nil {
		return Identity{}
	}

	identity := Identity{Name: firstOf(claims.Email, claims.Username, claims.Principal, claims.Name, claims.Subject)}
	if claims.Expiry > 0 {
		identity.Expires = time.Unix(claims.Expiry, 0).UTC()
	}

	return identity
}

func firstOf(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}

	return ""
}
