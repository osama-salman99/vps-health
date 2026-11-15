package authz

import (
	"regexp"
	"strings"
)

// Health's privileges. View is every page, read and live feed; Edit is anything that
// changes state (warnings seen, phone sign-up, a speed test). Deploying is Deploy's
// (deploy.example.test) and needs deploy:edit there; Health cannot deploy at all.
const (
	View = "health:view"
	Edit = "health:edit"
)

// A privilege is "<prefix>:<action>", or "<prefix>:*" for "any privilege of this app".
var privilegeName = regexp.MustCompile(`^[a-z0-9-]+:([a-z0-9-]+|\*)$`)

// ValidPrivilege says whether p is a privilege a route can require.
func ValidPrivilege(p string) bool { return privilegeName.MatchString(p) }

// prefix is the app part of a privilege ("health" for "health:view").
func prefix(p string) string {
	if i := strings.IndexByte(p, ':'); i > 0 {
		return p[:i]
	}
	return ""
}

// Principal is someone signed in: the owner, or a user with what osmosis-auth says they hold.
type Principal struct {
	User       string
	Owner      bool
	Privileges []string
}

// Has says whether p holds need. Holding "*" is everything; a need of "x:*" is met by
// any privilege of app x; anything else must match exactly.
func (p Principal) Has(need string) bool {
	if p.Owner {
		return true
	}
	wildcard := strings.HasSuffix(need, ":*")
	for _, h := range p.Privileges {
		if h == "*" || h == need || (wildcard && prefix(h) == prefix(need)) {
			return true
		}
	}
	return false
}

// HasAny says whether p holds any privilege of the app named by need's prefix.
func (p Principal) HasAny(need string) bool {
	return p.Has(prefix(need) + ":*")
}
