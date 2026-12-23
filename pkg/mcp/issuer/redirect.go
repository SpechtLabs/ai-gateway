package issuer

import (
	"net"
	"net/url"
	"strings"
)

// loopback reports whether an address is one of this computer's own, as a
// program on a person's computer uses to hear back from the browser.
func loopback(address *url.URL) bool {
	if address.Scheme != "http" {
		return false
	}

	host := address.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

// usable reports whether a browser may be sent to an address at all: an
// absolute address without a fragment and without a user, which is HTTPS,
// loopback HTTP, or a scheme an app on the computer registered for
// itself. `javascript:` and `data:` run or show what the address holds in
// the gateway's own origin, so they are named and refused.
func usable(redirect string) (*url.URL, bool) {
	address, parseErr := url.Parse(redirect)
	if parseErr != nil || !address.IsAbs() || address.Fragment != "" || address.User != nil || strings.ContainsAny(redirect, "\r\n\t ") {
		return nil, false
	}

	switch strings.ToLower(address.Scheme) {
	case "https":
		return address, address.Host != ""
	case "http":
		return address, loopback(address)
	case "javascript", "data", "vbscript", "file", "blob", "about":
		return nil, false
	default:
		// An app's own scheme, such as `cursor://`. RFC 8252 wants a dot
		// in it. Clients that are in use have none, and the name is no
		// protection either way.
		return address, true
	}
}

// matches reports whether the address a client asks to be sent back to is
// one it registered. They have to be the same string. The one exception
// is the port of a loopback address, which a program on a person's
// computer picks anew every time (RFC 8252, section 7.3).
func matches(registered, requested string) bool {
	if registered == requested {
		return true
	}

	known, knownOK := usable(registered)
	asked, askedOK := usable(requested)

	if !knownOK || !askedOK || !loopback(known) || !loopback(asked) {
		return false
	}

	return strings.EqualFold(known.Hostname(), asked.Hostname()) && known.EscapedPath() == asked.EscapedPath() && known.RawQuery == asked.RawQuery
}

// registered reports whether the address is one of a client's.
func registered(client Client, redirect string) bool {
	for _, known := range client.Redirects {
		if matches(known, redirect) {
			return true
		}
	}

	return false
}

// shownHost is the part of a redirect address a person is shown: where
// their browser goes after they say yes.
func shownHost(redirect string) string {
	address, usableAddress := usable(redirect)
	if !usableAddress {
		return redirect
	}

	if loopback(address) {
		return "this computer"
	}

	if address.Scheme != "https" {
		return "the app that registered " + address.Scheme + "://"
	}

	return address.Host
}
