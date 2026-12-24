package discovery

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/textproto"
	"regexp"
	"strings"

	"github.com/sghanna/yhmcli/internal/message"
	"github.com/sghanna/yhmcli/internal/model"
)

// Never match partial IDs, display subjects, or arbitrary prose in References.
var messageID = regexp.MustCompile(`<[^<>[:space:][:cntrl:]]+>`)

func exactID(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "<") {
		s = "<" + s + ">"
	}
	if messageID.FindString(s) != s {
		return ""
	}
	return s
}

// Headers reads a header block from Mail or IMAP. The private fields are
// consumed here, never emitted or used as mailbox IDs by other commands.
func Headers(raw []byte) model.Row {
	if len(raw) == 0 {
		return nil
	}
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	if i := bytes.Index(raw, []byte("\n\n")); i >= 0 {
		raw = raw[:i]
	}
	raw = bytes.TrimRight(raw, "\n")
	if len(raw) == 0 {
		return nil
	}
	sum := sha256.Sum256(raw)
	raw = append(raw, '\n', '\n')
	h, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	if err != nil || len(h) == 0 {
		return nil
	}
	detail, err := message.Details(raw, "headers")
	if err != nil {
		return nil
	}
	id := ""
	if values := h.Values("Message-ID"); len(values) == 1 {
		id = exactID(values[0])
	}
	var links []string
	for _, field := range []string{"References", "In-Reply-To"} {
		for _, value := range h.Values(field) {
			links = append(links, messageID.FindAllString(value, -1)...)
		}
	}
	conversation := id
	if len(links) > 0 {
		conversation = links[0]
	}
	// Copies delivered to different folders may add Received, DKIM or
	// delivery fields. Use stable author headers for linkage only. The
	// separate full header digest still controls copy consolidation.
	var stable [][]string
	for _, key := range []string{"Date", "From", "To", "Cc", "Subject", "In-Reply-To", "References"} {
		stable = append(stable, h.Values(key))
	}
	normalized, _ := json.Marshal(stable)
	threadKey := sha256.Sum256(normalized)
	facts := model.Row{"_threadKey": hex.EncodeToString(threadKey[:]), "_mid": id, "_links": links, "_fingerprint": hex.EncodeToString(sum[:]),
		"to": detail["to"], "cc": detail["cc"], "internetMessageId": id, "conversationId": conversation}
	if replies := messageID.FindAllString(strings.Join(h.Values("In-Reply-To"), " "), -1); len(replies) > 0 {
		facts["inReplyTo"] = replies
	}
	for _, field := range []string{"To", "Cc", "From"} {
		var missing bool
		if field == "From" {
			missing = detail["from"] == ""
		} else {
			a, _ := detail[strings.ToLower(field)].([]string)
			missing = len(a) == 0
		}
		if missing && strings.TrimSpace(h.Get(field)) != "" {
			facts["_bad"+field] = true
		}
	}
	return facts
}
