// Package site is the one place Health reads its settings from the environment: the
// site's domain (BASE_DOMAIN, e.g. example.org), its data folder, and the switches for
// the parts that are off until set up.
package site

import (
	"os"
	"strings"
)

// Domain is the site's domain, or "" when it is not set.
func Domain() string { return os.Getenv("BASE_DOMAIN") }

// URL is https://<sub>.<domain><path>, or https://<domain><path> when sub is "".
func URL(sub, path string) string {
	h := Domain()
	if sub != "" {
		h = sub + "." + h
	}
	return "https://" + h + path
}

// OnDomain reports whether host is the domain itself or a name under it.
func OnDomain(host string) bool {
	d := Domain()
	return d != "" && (host == d || strings.HasSuffix(host, "."+d))
}

// Env is the setting k, or dflt when it is not set.
func Env(k, dflt string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return dflt
}

// On reports whether the switch k is set to on (on, true, 1 or yes).
func On(k string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(k))) {
	case "on", "true", "1", "yes":
		return true
	}
	return false
}

// Data is the path of name in Health's data folder (HEALTH_DIR, usually /opt/vps-health).
func Data(name string) string { return Env("HEALTH_DIR", "/opt/vps-health") + "/" + name }
