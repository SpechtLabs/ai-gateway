package session

import (
	"net/http"
	"time"
)

const (
	// sessionCookie holds the ID of the session.
	sessionCookie = "aigw-session"

	// signInCookie ties a sign-in to the browser that started it.
	signInCookie = "aigw-sign-in"
)

// cookieName adds the prefix that makes browsers refuse the cookie from
// subdomains and without TLS. That prefix demands the path `/`, which would
// send the cookie to whatever else shares the address. So a gateway below a
// path uses the weaker one, which only demands TLS, and names its path.
func (manager *Manager) cookieName(name string) string {
	if manager.insecure() {
		return name
	}

	if manager.prefix() != "" {
		return "__Secure-" + name
	}

	return "__Host-" + name
}

// setCookie sets a cookie, or removes it when there is no value. Lax is
// needed, because the way back from the issuer starts at another site.
func (manager *Manager) setCookie(writer http.ResponseWriter, name, value string, keep time.Duration) {
	age := int(keep.Seconds())
	if value == "" {
		age = -1
	}

	http.SetCookie(writer, &http.Cookie{ //nolint:gosec // Secure is only off on the developer's own machine.
		Name: manager.cookieName(name), Value: value, Path: manager.prefix() + "/", MaxAge: age,
		HttpOnly: true, Secure: !manager.insecure(), SameSite: http.SameSiteLaxMode,
	})
}
