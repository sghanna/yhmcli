package apple

import (
	"errors"
	"strings"

	"github.com/sghanna/yhmcli/internal/discovery"
	"github.com/sghanna/yhmcli/internal/model"
)

// bounded reads a capped set of individual messages. It never uses the legacy
// whole-folder metadata listing, even when the cap is larger than the folder.
func bounded(o *model.Options, email string) (model.Row, error) {
	var seed identity
	var err error
	if o.ID != "" {
		seed, err = decode(email, o.ID)
		if err != nil {
			return nil, err
		}
	}
	native := seed.native
	call := func(req model.Row) (response, error) {
		req["account"] = email
		if native != "" {
			req["accountId"] = native
		}
		d, e := fetch(req, o.Timeout)
		if e != nil {
			for _, code := range []string{"closed", "denied", "changed", "folder", "account", "ambiguous", "settings", "stale"} {
				if bridgeErrors[code] != e.Error() {
					continue
				}
				switch code {
				case "folder":
					code = "ambiguous-folder"
				case "settings", "ambiguous", "stale":
					code = "account"
				}
				return d, discovery.Failure(code)
			}
			if e.Error() == "Apple Mail timed out. Narrow the search or increase --timeout." {
				return d, discovery.Failure("timeout")
			}
			if e.Error() == "Apple Mail account mismatch. Refresh mail list." {
				return d, discovery.Failure("account")
			}
			return d, e
		}
		native = d.AccountID
		return d, nil
	}
	resolve := func(role string) (string, error) {
		d, e := call(model.Row{"action": "mail.folders.list", "role": role})
		if e != nil {
			return "", e
		}
		if len(d.Results) != 1 || str(d.Results[0], "id") == "" {
			return "", discovery.Failure("ambiguous-folder")
		}
		return str(d.Results[0], "id"), nil
	}
	scan := func(folder string) (discovery.Batch, error) {
		batch := discovery.Batch{}
		limit := o.ScanLimit
		if limit == 0 {
			limit = 250
		}
		if limit < 1 || limit > 10000 {
			return batch, errors.New("Scan limit must be between 1 and 10000.")
		}
		req := model.Row{"action": "mail.scan", "folder": folder, "scanLimit": limit,
			"query": o.Query, "sender": o.Sender, "subject": o.Subject, "after": o.After, "before": o.Before,
			"unread": o.Unread, "flagged": o.Flagged, "noBody": o.NoBody || o.Path == "mail.thread",
			"hasAttachment": o.HasAttachment}
		if len(o.To) > 0 {
			req["to"] = o.To[0]
		}
		if seed.folder == folder {
			req["seedUID"] = seed.uid
		}
		d, e := call(req)
		if e != nil {
			return batch, e
		}
		if d.Folder != folder || d.Scanned < 0 || d.Scanned > limit || len(d.Results) > d.Scanned {
			return batch, errors.New("Unexpected Apple Mail scan metadata. Refresh mail list.")
		}
		batch.Truncated, batch.Warning, batch.Scanned = d.Truncated, d.Warning, d.Scanned
		seen := map[int64]bool{}
		for _, item := range d.Results {
			id, e := uid(item)
			if e != nil || seen[id] {
				return batch, errors.New("Invalid Apple Mail scan identity.")
			}
			seen[id] = true
			if _, ok := item["flagged"].(bool); !ok {
				return batch, errors.New("Invalid Apple Mail flag metadata.")
			}
			row, e := convert(req, d, item, "")
			if e != nil {
				return batch, e
			}
			if seed.folder == folder && id == seed.uid && row["id"] != o.ID {
				return batch, errors.New("Message identity changed. Refresh mail list.")
			}
			headers := discovery.Headers([]byte(str(item, "headers")))
			if headers == nil {
				if !strings.Contains(batch.Warning, "headers were") {
					batch.Warning = strings.TrimSpace(batch.Warning + " Some message headers were unavailable or malformed.")
				}
				continue
			}
			for k, v := range headers {
				switch k {
				case "id", "receivedDateTime", "from", "subject", "isRead", "flag", "parentFolderId":
				default:
					row[k] = v
				}
			}
			if o.HasAttachment {
				has, ok := item["hasAttachments"].(bool)
				if !ok {
					if !strings.Contains(batch.Warning, "Attachment metadata") {
						batch.Warning = strings.TrimSpace(batch.Warning + " Attachment metadata was unavailable for some messages.")
					}
					continue
				}
				row["hasAttachments"] = has
			}
			batch.Rows = append(batch.Rows, row)
		}
		return batch, nil
	}
	return discovery.Run(o, seed.folder, resolve, scan)
}
