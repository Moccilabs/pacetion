package editorschema

import (
	"slices"

	"github.com/google/uuid"
)

// Mention is one place in a text that names a person. Its ID stays the same while the text around it changes.
type Mention struct{ ID, UserID uuid.UUID }

// Embeds are what a text has besides words. The text itself only has their IDs.
type Embeds struct {
	Mentions []Mention
	Items    []uuid.UUID
	Files    []uuid.UUID
}

// EmbedsOf finds the embeds in valid blocks, each once.
func EmbedsOf(blocks []any) Embeds {
	var found Embeds
	seen := map[uuid.UUID]bool{}
	once := func(value any, add func(id uuid.UUID)) {
		text, _ := value.(string)
		if id, err := uuid.Parse(text); err == nil && !seen[id] {
			seen[id] = true
			add(id)
		}
	}
	var read func(value any)
	read = func(value any) {
		switch value := value.(type) {
		case []any:
			for _, one := range value {
				read(one)
			}
		case map[string]any:
			props, _ := value["props"].(map[string]any)
			switch value["type"] {
			case "mention":
				once(props["id"], func(id uuid.UUID) {
					user, _ := props["user"].(string)
					if userID, err := uuid.Parse(user); err == nil {
						found.Mentions = append(found.Mentions, Mention{ID: id, UserID: userID})
					}
				})
			case "workItem":
				once(props["item"], func(id uuid.UUID) { found.Items = append(found.Items, id) })
			case "image":
				once(props["file"], func(id uuid.UUID) { found.Files = append(found.Files, id) })
			}
			for _, inside := range []string{"content", "rows", "cells", "children"} {
				read(value[inside])
			}
		}
	}
	read(blocks)
	return found
}

// Mentioned returns who hears of new mentions, by the person who most likely wrote them. by lists who has
// typed since the last copy of the text, the latest at the end: nobody knows who of them it was. Nobody
// mentions themselves, so it was somebody else, if there is one.
func Mentioned(people, by []uuid.UUID) map[uuid.UUID][]uuid.UUID {
	mentioned := map[uuid.UUID][]uuid.UUID{}
	for _, id := range people {
		actor := uuid.Nil
		for _, typed := range by {
			if typed != id || actor == uuid.Nil {
				actor = typed
			}
		}
		if !slices.Contains(mentioned[actor], id) {
			mentioned[actor] = append(mentioned[actor], id)
		}
	}
	return mentioned
}
