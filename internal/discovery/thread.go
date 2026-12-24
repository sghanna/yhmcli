package discovery

import (
	"errors"

	"github.com/sghanna/yhmcli/internal/model"
)

// Walk the connected component of the seed in the bipartite graph of
// messages and exact RFC message IDs. Never infer a reply from a subject.
func related(rows []model.Row, o *model.Options, warn func(string)) ([]model.Row, error) {
	byToken := map[string][]int{}
	fingerprints := map[string]string{}
	ambiguous := map[string]bool{}
	seed := -1
	for i, row := range rows {
		if o.ID != "" && text(row, "id") == o.ID {
			seed = i
		}
		if mid := text(row, "_mid"); mid != "" {
			fp := text(row, "_threadKey")
			if prior, exists := fingerprints[mid]; exists && prior != fp {
				ambiguous[mid] = true
			}
			fingerprints[mid] = fp
			byToken[mid] = append(byToken[mid], i)
		}
		links, _ := row["_links"].([]string)
		for _, ref := range links {
			byToken[ref] = append(byToken[ref], i)
		}
	}
	var queue []int
	selected := make([]bool, len(rows))
	add := func(index int) {
		if !selected[index] {
			selected[index] = true
			queue = append(queue, index)
		}
	}
	used := map[string]bool{}
	visit := func(key string) {
		if key == "" || used[key] {
			return
		}
		used[key] = true
		if ambiguous[key] {
			warn("A Message-ID belongs to different messages. Ambiguous links were skipped.")
			return
		}
		if _, ok := fingerprints[key]; !ok {
			warn("A referenced message was missing from the scanned headers.")
		}
		for _, index := range byToken[key] {
			add(index)
		}
	}
	if o.ID != "" {
		if seed < 0 {
			return nil, errors.New("Seed message unavailable or changed. Refresh its listing and check the search scope.")
		}
		add(seed)
	} else {
		visit(exactID(o.Conversation))
	}
	result := make([]model.Row, 0, len(queue))
	for i := 0; i < len(queue); i++ {
		row := rows[queue[i]]
		mid := text(row, "_mid")
		if mid == "" {
			warn("A linked message has no usable Message-ID. Some replies may be missing.")
		}
		visit(mid)
		links, _ := row["_links"].([]string)
		for _, ref := range links {
			visit(ref)
		}
		result = append(result, row)
	}
	return result, nil
}
