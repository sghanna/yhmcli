package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/sghanna/yhmcli/internal/model"
)

func safe(s string, multiline bool) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) || (multiline && (r == '\n' || r == '\t')) {
			return r
		}
		return ' '
	}, s)
}

func cell(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func wrap(v any) any {
	tag := func(s string) string { return "<untrusted>" + html.EscapeString(s) + "</untrusted>" }
	switch x := v.(type) {
	case []string:
		a := make([]string, len(x))
		for i, s := range x {
			a[i] = tag(s)
		}
		return a
	case []model.Row:
		a := make([]string, len(x))
		for i, s := range x {
			a[i] = tag(cell(s))
		}
		return a
	case []any:
		a := make([]string, len(x))
		for i, s := range x {
			a[i] = tag(cell(s))
		}
		return a
	default:
		return tag(cell(v))
	}
}

func render(out io.Writer, o *model.Options, result model.Row) error {
	if raw, ok := result["_raw"].([]byte); ok {
		if isTTY(out) {
			return errors.New("redirect EML to a file or use --out")
		}
		_, err := out.Write(raw)
		return err
	}
	rows, listing := result["results"].([]model.Row)
	if !listing {
		rows = []model.Row{result}
	} else if rows == nil {
		rows = []model.Row{}
		result["results"] = rows
	}
	var selected []string
	for _, f := range strings.Split(o.Select, ",") {
		if f = strings.TrimSpace(f); f != "" {
			selected = append(selected, f)
		}
	}
	for _, row := range rows {
		if o.Concise {
			delete(row, "body")
			delete(row, "bodyPreview")
		}
		for k, v := range row {
			if len(selected) > 0 && !slices.Contains(selected, k) {
				delete(row, k)
				continue
			}
			if o.WrapUntrusted {
				switch k {
				case "from", "to", "cc", "bcc", "subject", "body", "bodyPreview", "comment", "name", "displayName", "conversationId", "internetMessageId", "contentType", "recipients", "attachments", "parentFolderId", "saved", "flags", "delimiter":
					row[k] = wrap(v)
				}
			}
		}
	}
	if o.JSON {
		encoder := json.NewEncoder(out)
		if listing && o.ResultsOnly {
			return encoder.Encode(rows)
		}
		return encoder.Encode(result)
	}
	var buf strings.Builder
	fields := selected
	if len(fields) == 0 {
		seen := map[string]bool{}
		for _, row := range rows {
			for k := range row {
				if !seen[k] {
					fields = append(fields, k)
					seen[k] = true
				}
			}
		}
		sort.Strings(fields)
	}
	if len(rows) == 0 && !o.Plain {
		fmt.Fprintln(&buf, "No results.")
	}
	for i, row := range rows {
		switch {
		case o.Plain:
			values := make([]string, len(fields))
			for j, k := range fields {
				values[j] = safe(cell(row[k]), false)
			}
			fmt.Fprintln(&buf, strings.Join(values, "\t"))
		case o.Path == "mail.get" && len(selected) == 0 && (o.Format == "text" || o.Format == "html") && row["body"] != nil:
			fmt.Fprintln(&buf, safe(cell(row["body"]), true))
		case listing && len(selected) == 0 && row["subject"] != nil && row["id"] != nil:
			mark := " "
			if row["isRead"] == false {
				mark = "*"
			}
			fmt.Fprintln(&buf, mark, safe(cell(row["receivedDateTime"]), false), safe(cell(row["from"]), false), safe(cell(row["subject"]), false))
			fmt.Fprintln(&buf, "  "+safe(cell(row["id"]), false))
			if v := row["warning"]; v != nil {
				fmt.Fprintln(&buf, safe(cell(v), false))
			}
		default:
			if i > 0 {
				fmt.Fprintln(&buf)
			}
			for _, k := range fields {
				if v, ok := row[k]; ok {
					fmt.Fprintf(&buf, "%s  %s\n", safe(k, false), safe(cell(v), k == "body"))
				}
			}
		}
	}
	if listing && result["deltaToken"] != nil && !o.ResultsOnly && !o.Plain {
		fmt.Fprintln(&buf, "deltaComplete", result["deltaComplete"])
		fmt.Fprintln(&buf, "deltaToken", safe(cell(result["deltaToken"]), false))
	}
	_, err := io.WriteString(out, buf.String())
	return err
}
