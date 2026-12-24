package discovery

import "errors"

// Failure describes a known failure without reflecting a server or script error.
type Failure string

var messages = map[Failure]string{
	"closed":           "Open Apple Mail first and let it sync.",
	"denied":           "Apple Mail automation is unavailable.",
	"changed":          "Mail or message state changed during the scan. Check synchronization and refresh the listing.",
	"timeout":          "Apple Mail timed out. Narrow the scan or increase --timeout.",
	"ambiguous-folder": "Could not identify one matching folder. Check mail folders list.",
	"account":          "Cannot verify the selected account.",
	"transport":        "Yahoo IMAP connection failed or timed out.",
	"other":            "Check folder names, account access and connection.",
}

func (e Failure) Error() string { return messages[e] }
func failureCode(err error) Failure {
	var e Failure
	if errors.As(err, &e) && messages[e] != "" {
		return e
	}
	return "other"
}
