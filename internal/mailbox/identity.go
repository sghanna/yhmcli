package mailbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

func mailboxArg(name string) (string, error) {
	if _, e := quote(name); e != nil {
		return "", e
	}
	if !utf8.ValidString(name) {
		return "", errors.New("Invalid folder name.")
	}
	var b strings.Builder
	var pending []rune
	flush := func() {
		if len(pending) == 0 {
			return
		}
		units := utf16.Encode(pending)
		raw := make([]byte, len(units)*2)
		for i, u := range units {
			binary.BigEndian.PutUint16(raw[i*2:], u)
		}
		b.WriteByte('&')
		b.WriteString(strings.ReplaceAll(base64.RawStdEncoding.EncodeToString(raw), "/", ","))
		b.WriteByte('-')
		pending = nil
	}
	for _, r := range name {
		if r >= 32 && r <= 126 {
			flush()
			if r == '&' {
				b.WriteString("&-")
			} else {
				b.WriteRune(r)
			}
		} else {
			pending = append(pending, r)
		}
	}
	flush()
	return quote(b.String())
}
func mailboxName(s string) (string, error) {
	var b strings.Builder
	for len(s) > 0 {
		if s[0] < 32 || s[0] > 126 {
			return "", errors.New("Invalid encoded folder name.")
		}
		if s[0] != '&' {
			b.WriteByte(s[0])
			s = s[1:]
			continue
		}
		end := strings.IndexByte(s, '-')
		if end < 0 {
			return "", errors.New("Invalid encoded folder name.")
		}
		if end == 1 {
			b.WriteByte('&')
		} else {
			if strings.ContainsAny(s[1:end], "/\r\n") {
				return "", errors.New("Invalid encoded folder name.")
			}
			raw, e := base64.RawStdEncoding.Strict().DecodeString(strings.ReplaceAll(s[1:end], ",", "/"))
			if e != nil || len(raw)%2 != 0 {
				return "", errors.New("Invalid encoded folder name.")
			}
			units := make([]uint16, len(raw)/2)
			for i := range units {
				units[i] = binary.BigEndian.Uint16(raw[i*2:])
			}
			for i := 0; i < len(units); i++ {
				u := units[i]
				if u < 32 || u == 127 {
					return "", errors.New("Invalid encoded folder name.")
				}
				if u >= 0xd800 && u <= 0xdbff {
					if i+1 >= len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
						return "", errors.New("Invalid encoded folder name.")
					}
					i++
				} else if u >= 0xdc00 && u <= 0xdfff {
					return "", errors.New("Invalid encoded folder name.")
				}
			}
			b.WriteString(string(utf16.Decode(units)))
		}
		s = s[end+1:]
	}
	return b.String(), nil
}

// asciiJSON provides a stable ID representation with escaped non-ASCII characters.
func asciiJSON(v any) []byte {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(v)
	raw := bytes.TrimSuffix(buffer.Bytes(), []byte("\n"))
	var b strings.Builder
	for _, r := range string(raw) {
		if r < 128 {
			b.WriteRune(r)
		} else if r <= 0xffff {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			a, z := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, a, z)
		}
	}
	return []byte(b.String())
}
func accountHash(account string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(account))) }
func encodeID(account, folder string, validity, uid uint32) string {
	return "y1." + base64.RawURLEncoding.EncodeToString(asciiJSON([]any{accountHash(account)[:24], folder, validity, uid}))
}

var invalidID = errors.New("Invalid ID for this account. Copy a current ID from mail list.")

func decodeID(account, token string) (folder string, validity, uid uint32, err error) {
	err = invalidID
	if !strings.HasPrefix(token, "y1.") || len(token) > 1<<20 {
		return
	}
	raw, e := base64.RawURLEncoding.Strict().DecodeString(token[3:])
	if e != nil {
		return
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil || len(parts) != 4 {
		return
	}
	var owner string
	if json.Unmarshal(parts[0], &owner) != nil || json.Unmarshal(parts[1], &folder) != nil || json.Unmarshal(parts[2], &validity) != nil || json.Unmarshal(parts[3], &uid) != nil || validity == 0 || uid == 0 {
		return
	}
	if _, e = mailboxArg(folder); e != nil {
		return
	}
	if encodeID(account, folder, validity, uid) != token {
		return
	}
	err = nil
	return
}
