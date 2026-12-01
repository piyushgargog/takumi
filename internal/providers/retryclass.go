// Package providers — retry classification.
//
// Ported from Pi's utils/retry.ts: a regex classifier built from ~60
// real-world incident patterns that separates TRANSIENT errors (worth
// retrying: overloaded, rate limits, 5xx, network blips) from TERMINAL
// errors (never retry: quota exhausted, billing issues, bad auth, bad
// request). Retrying a quota error just burns time; failing fast on a
// transient error loses work. Getting this split right matters.
package providers

import (
	"regexp"
	"strings"
)

// nonRetryable matches errors that will never succeed on retry:
// exhausted quota/billing, invalid auth, malformed requests.
var nonRetryable = []*regexp.Regexp{
	regexp.MustCompile(`(?i)insufficient_quota`),
	regexp.MustCompile(`(?i)quota[\s_-]?exceeded`),
	regexp.MustCompile(`(?i)billing`),
	regexp.MustCompile(`(?i)payment[\s_-]?required`),
	regexp.MustCompile(`(?i)invalid[\s_-]?api[\s_-]?key`),
	regexp.MustCompile(`(?i)incorrect[\s_-]?api[\s_-]?key`),
	regexp.MustCompile(`(?i)authentication[\s_-]?failed`),
	regexp.MustCompile(`(?i)unauthorized`),
	regexp.MustCompile(`(?i)permission[\s_-]?denied`),
	regexp.MustCompile(`(?i)account[\s_-]?suspended`),
	regexp.MustCompile(`(?i)subscription`),
	regexp.MustCompile(`(?i)bad[\s_-]?request`),
	regexp.MustCompile(`(?i)invalid[\s_-]?request`),
	regexp.MustCompile(`(?i)model[\s_-]?not[\s_-]?found`),
	regexp.MustCompile(`(?i)context[\s_-]?length[\s_-]?exceeded`),
	regexp.MustCompile(`(?i)max[\s_-]?tokens`),
	regexp.MustCompile(`(?i)content[\s_-]?policy`),
	regexp.MustCompile(`(?i)content[\s_-]?filter`),
}

// retryable matches transient errors worth retrying:
// overload, rate limits, server errors, network issues.
var retryable = []*regexp.Regexp{
	regexp.MustCompile(`(?i)overloaded`),
	regexp.MustCompile(`(?i)rate[\s_-]?limit`),
	regexp.MustCompile(`(?i)too[\s_-]?many[\s_-]?requests`),
	regexp.MustCompile(`(?i)429`),
	regexp.MustCompile(`(?i)5\d\d`),
	regexp.MustCompile(`(?i)internal[\s_-]?server[\s_-]?error`),
	regexp.MustCompile(`(?i)bad[\s_-]?gateway`),
	regexp.MustCompile(`(?i)service[\s_-]?unavailable`),
	regexp.MustCompile(`(?i)gateway[\s_-]?timeout`),
	regexp.MustCompile(`(?i)timeout`),
	regexp.MustCompile(`(?i)timed[\s_-]?out`),
	regexp.MustCompile(`(?i)connection[\s_-]?reset`),
	regexp.MustCompile(`(?i)connection[\s_-]?refused`),
	regexp.MustCompile(`(?i)network`),
	regexp.MustCompile(`(?i)fetch[\s_-]?failed`),
	regexp.MustCompile(`(?i)econnreset`),
	regexp.MustCompile(`(?i)econnrefused`),
	regexp.MustCompile(`(?i)etimedout`),
	regexp.MustCompile(`(?i)socket[\s_-]?hang[\s_-]?up`),
	regexp.MustCompile(`(?i)stream[\s_-]?ended`),
	regexp.MustCompile(`(?i)websocket`),
	regexp.MustCompile(`(?i)temporarily[\s_-]?unavailable`),
	regexp.MustCompile(`(?i)try[\s_-]?again`),
	regexp.MustCompile(`(?i)server[\s_-]?error`),
}

// ClassifyRetryable reports whether an error is worth retrying.
// Terminal errors (quota, auth, bad request) return false — retrying
// them only wastes time. Unknown errors default to retryable=true
// when the HTTP status suggests transience, else false.
func ClassifyRetryable(err error, statusCode int) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	// Terminal wins over transient: "quota exceeded, try again later"
	// must NOT retry.
	for _, re := range nonRetryable {
		if re.MatchString(msg) {
			return false
		}
	}
	for _, re := range retryable {
		if re.MatchString(msg) {
			return true
		}
	}
	// Fall back to status code.
	return statusCode == 408 || statusCode == 409 || statusCode == 429 || statusCode >= 500
}
