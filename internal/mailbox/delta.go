package mailbox

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/sghanna/yhmcli/internal/model"
)

const maxToken = 2 * 1024 * 1024
const maxUIDs = 250000

var tokenAlphabet = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var invalidDelta = errors.New("Invalid delta token, exceeded token limits, or account/folder/UIDVALIDITY mismatch. Restart delta without a token.")

func (b *box) decodeDelta(token string) (map[uint32]uint8, error) {
	state := map[uint32]uint8{}
	if token == "" {
		return state, nil
	}
	if len(token) > maxToken || !strings.HasPrefix(token, "yd1.") || !tokenAlphabet.MatchString(token[4:]) {
		return nil, invalidDelta
	}
	raw, e := base64.RawURLEncoding.Strict().DecodeString(token[4:])
	if e != nil {
		return nil, invalidDelta
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil || len(parts) != 4 {
		return nil, invalidDelta
	}
	var owner, folder string
	var validity uint32
	if json.Unmarshal(parts[0], &owner) != nil || json.Unmarshal(parts[1], &folder) != nil || json.Unmarshal(parts[2], &validity) != nil || owner != accountHash(b.account) || folder != b.folder || validity != b.validity {
		return nil, invalidDelta
	}
	var runs [][]uint32
	if string(parts[3]) == "null" || json.Unmarshal(parts[3], &runs) != nil || runs == nil || len(runs) > maxUIDs {
		return nil, invalidDelta
	}
	var previous uint32
	for _, r := range runs {
		if len(r) != 3 || r[0] <= previous || r[1] < r[0] || r[2] > 3 || uint64(r[1])-uint64(r[0])+1 > uint64(maxUIDs-len(state)) {
			return nil, invalidDelta
		}
		for u := uint64(r[0]); u <= uint64(r[1]); u++ {
			state[uint32(u)] = uint8(r[2])
		}
		previous = r[1]
	}
	return state, nil
}
func (b *box) encodeDelta(state map[uint32]uint8) (string, error) {
	if len(state) > maxUIDs {
		return "", errors.New("Delta state exceeds the 2 MiB token or 250,000-message limit.")
	}
	uids := make([]uint32, 0, len(state))
	for u := range state {
		uids = append(uids, u)
	}
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	runs := [][3]uint32{}
	for _, u := range uids {
		flags := uint32(state[u])
		if len(runs) > 0 && uint64(runs[len(runs)-1][1])+1 == uint64(u) && runs[len(runs)-1][2] == flags {
			runs[len(runs)-1][1] = u
		} else {
			runs = append(runs, [3]uint32{u, u, flags})
		}
	}
	token := "yd1." + base64.RawURLEncoding.EncodeToString(asciiJSON([]any{accountHash(b.account), b.folder, b.validity, runs}))
	if len(token) > maxToken {
		return "", errors.New("Delta state exceeds the 2 MiB token or 250,000-message limit.")
	}
	return token, nil
}
func (b *box) delta(token string, top int) (model.Row, error) {
	if top < 1 {
		return nil, errors.New("Delta --top must be a positive integer.")
	}
	if !b.uidOnly {
		return nil, errors.New("Delta requires Yahoo UIDONLY support for complete folder snapshots.")
	}
	if b.folder == "" || b.validity == 0 {
		return nil, errors.New("Select a folder with a valid UIDVALIDITY before delta.")
	}
	previous, e := b.decodeDelta(token)
	if e != nil {
		return nil, e
	}
	sets := []map[uint32]bool{}
	for _, terms := range [][]string{{"UNDELETED"}, {"UNDELETED", "SEEN"}, {"UNDELETED", "FLAGGED"}} {
		uids, e := b.search(terms, 0, true, 0)
		if e != nil {
			return nil, e
		}
		set := map[uint32]bool{}
		for _, u := range uids {
			if u == 0 || set[u] {
				return nil, errors.New("Invalid or duplicate UID in delta search results.")
			}
			set[u] = true
		}
		sets = append(sets, set)
	}
	current := map[uint32]uint8{}
	for u := range sets[0] {
		var f uint8
		if sets[1][u] {
			f |= 1
		}
		if sets[2][u] {
			f |= 2
		}
		current[u] = f
	}
	return b.deltaChanges(previous, current, top)
}
func (b *box) deltaChanges(previous, current map[uint32]uint8, top int) (model.Row, error) {
	changed := map[uint32]bool{}
	for u, f := range previous {
		if cf, ok := current[u]; !ok || f != cf {
			changed[u] = true
		}
	}
	for u, f := range current {
		if pf, ok := previous[u]; !ok || f != pf {
			changed[u] = true
		}
	}
	uids := make([]uint32, 0, len(changed))
	for u := range changed {
		uids = append(uids, u)
	}
	// Near the state limit a page of additions could temporarily exceed
	// maxUIDs. In that case report removals before the new messages.
	nearLimit := len(previous)+top > maxUIDs
	sort.Slice(uids, func(i, j int) bool {
		if nearLimit {
			_, a := current[uids[i]]
			_, b := current[uids[j]]
			if a != b {
				return !a
			}
		}
		return uids[i] < uids[j]
	})
	complete := len(uids) <= top
	if len(uids) > top {
		uids = uids[:top]
	}
	rows := []model.Row{}
	for _, u := range uids {
		row := model.Row{"id": b.identifier(u)}
		if f, ok := current[u]; ok {
			row["isRead"] = f&1 != 0
			flag := "notFlagged"
			if f&2 != 0 {
				flag = "flagged"
			}
			row["flag"] = model.Row{"flagStatus": flag}
			previous[u] = f
		} else {
			row["removed"] = true
			delete(previous, u)
		}
		rows = append(rows, row)
	}
	token, e := b.encodeDelta(previous)
	if e != nil {
		return nil, e
	}
	return model.Row{"results": rows, "deltaComplete": complete, "deltaToken": token}, nil
}
