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
// subdomains and without TLS.
func (manager *Manager) cookieName(name string) string {
	if manager.insecure() {
		return name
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
		Name: manager.cookieName(name), Value: value, Path: "/", MaxAge: age,
		HttpOnly: true, Secure: !manager.insecure(), SameSite: http.SameSiteLaxMode,
	})
}
