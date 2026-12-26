package document

import "github.com/Moccilabs/pacetion/internal/platform/export"

// RegisterExport adds the tables of this module to the export of a workspace.
func RegisterExport(r *export.Registry) {
	r.Add(export.Table{
		Name: "documents", About: "Formatted texts, such as descriptions: content has the BlockNote blocks, plain_text only the words. owner_id is what they belong to.",
		Columns: "id owner_type owner_id content plain_text schema_version version created_at updated_by updated_at",
		LeftOut: map[string]string{
			"seed":   "What the editor starts from. content has the same text, or a newer one.",
			"state":  "How the editor stores what people write together. content has the same text.",
			"search": "The words of plain_text, for the search.",
		},
	})
}
