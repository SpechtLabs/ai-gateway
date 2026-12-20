package login

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	// secretService is the name a keychain has on the session bus: GNOME
	// Keyring, KWallet and KeePassXC all answer to it.
	secretService = "org.freedesktop.secrets"

	// probeTimeout bounds the question to the session bus.
	probeTimeout = 2 * time.Second
)

// keychainMissing says whether this machine has no keychain: there is no
// session bus, as on a server or in a container, or nothing on it offers
// to keep secrets. A keychain that is there and locked is not missing.
func keychainMissing() bool {
	if !hasSessionBus() {
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()

	bus, connectErr := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if connectErr != nil {
		return true
	}
	defer func() { _ = bus.Close() }()

	running := false
	if askErr := bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, secretService).Store(&running); askErr == nil && running {
		return false
	}

	// A keychain that isn't running yet starts when it is asked.
	var startable []string
	if listErr := bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.ListActivatableNames", 0).Store(&startable); listErr != nil {
		return true
	}

	return !slices.Contains(startable, secretService)
}

// hasSessionBus looks for the bus without starting one, which connecting
// would try on a machine that has none.
func hasSessionBus() bool {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return true
	}

	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if runtime == "" {
		return false
	}

	//nolint:gosec // The directory is the person's own, named by their session.
	_, statErr := os.Stat(filepath.Join(runtime, "bus"))

	return statErr == nil
}
