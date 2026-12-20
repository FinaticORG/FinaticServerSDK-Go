// Hand-written (not generated).

package finatic

import (
	"fmt"
	"regexp"
)

// Client and Session hold credentials (the company API key, the session id,
// the raw session response). Their fmt forms (%v, %+v, %#v, %s) print only
// non-secret fields, so logging one by mistake leaks nothing (COV15-20).

// Format implements fmt.Formatter.
func (c *Client) Format(f fmt.State, verb rune) {
	if c == nil {
		fmt.Fprint(f, "<nil>")
		return
	}
	c.mu.RLock()
	hasSession, companyID, userID := c.sessionID != "", c.companyID, c.userID
	c.mu.RUnlock()
	fmt.Fprintf(f, "finatic.Client{Environment:%s APIKey:%s Session:%s CompanyID:%s UserID:%s}",
		c.environment, redacted(c.apiKey != ""), redacted(hasSession), companyID, userID)
}

// Format implements fmt.Formatter.
func (s Session) Format(f fmt.State, verb rune) {
	fmt.Fprintf(f, "finatic.Session{SessionID:%s CompanyID:%s UserID:%s Status:%s Authenticated:%t ProvidedUserIDRejected:%t PortalConnectionManagementPending:%t}",
		redacted(s.SessionID != ""), s.CompanyID, s.UserID, s.Status, s.Authenticated,
		s.ProvidedUserIDRejected, s.PortalConnectionManagementPending)
}

func redacted(set bool) string {
	if set {
		return "[REDACTED]"
	}
	return `""`
}

// debugSecretHeaders matches credential headers in an httputil dump.
var debugSecretHeaders = regexp.MustCompile(`(?im)^((?:x-api-key|x-session-id|authorization|proxy-authorization|cookie|set-cookie|x-finatic-signature)[ \t]*:)[^\r\n]*`)

// redactDebugDump is what Configuration.Debug logs: the generated client dumps
// headers only (bodies carry session ids, webhook secrets and realtime
// tickets), and the credential headers are masked (COV15-08).
func redactDebugDump(dump []byte) string {
	return debugSecretHeaders.ReplaceAllString(string(dump), "$1 [REDACTED]")
}
