package support

import (
	"os"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

// SessionStore returns the place where `aigw login` keeps the session.
func SessionStore() (*login.Store, humane.Error) {
	directory, directoryErr := os.UserCacheDir()
	if directoryErr != nil {
		return nil, humane.Wrap(directoryErr, "Your cache directory is unknown.", "Set HOME.")
	}

	return login.NewStore(directory), nil
}
