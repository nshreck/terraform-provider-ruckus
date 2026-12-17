package provider

import (
	"regexp"
)

// serviceTicketPattern matches a serviceTicket value inside any string —
// most importantly inside URLs embedded in *url.Error messages, which
// net/http returns verbatim on transport failures (timeouts, TLS errors,
// connection refused). The value ends at the next query separator,
// whitespace, or quote.
var serviceTicketPattern = regexp.MustCompile(`(?i)(serviceTicket=)[^&\s"']+`)

// redactString masks any serviceTicket value that appears in s.
// Use it whenever a request URL (or text that may contain one) is
// written to Terraform diagnostics.
func redactString(s string) string {
	return serviceTicketPattern.ReplaceAllString(s, "${1}REDACTED")
}

// redacted returns err's message with any serviceTicket value masked.
// It must be used instead of err.Error() for every error that may wrap
// an HTTP transport failure: *url.Error embeds the full request URL,
// including the serviceTicket query parameter, and printing it verbatim
// would leak a live admin session ticket into console and CI logs.
func redacted(err error) string {
	if err == nil {
		return ""
	}
	return redactString(err.Error())
}
