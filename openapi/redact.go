// Hand-written (not generated).

package openapi

import "regexp"

// debugSecretHeaders matches credential headers in an httputil dump.
var debugSecretHeaders = regexp.MustCompile(`(?im)^((?:x-api-key|x-session-id|authorization|proxy-authorization|cookie|set-cookie|x-finatic-signature)[ \t]*:)[^\r\n]*`)

// redactDebugDump is what Configuration.Debug logs: the generated client dumps
// headers only (bodies carry session ids, webhook secrets and realtime
// tickets), and the credential headers are masked (COV15-08).
func redactDebugDump(dump []byte) string {
	return debugSecretHeaders.ReplaceAllString(string(dump), "$1 [REDACTED]")
}
