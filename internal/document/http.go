package document

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type editorBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

type documentBody struct {
	Version       int32       `json:"version" doc:"Send it along when you save the text. It is 0 as long as nobody has written anything."`
	SchemaVersion int32       `json:"schema_version" doc:"The version of the editor schema that the text was written with. A client with an older one shows the text and does not change it."`
	Content       []any       `json:"content" nullable:"false" doc:"BlockNote blocks, as packages/editor-schema/schema.json describes them."`
	UpdatedAt     *time.Time  `json:"updated_at,omitempty" doc:"Missing as long as nobody has written anything."`
	UpdatedBy     *editorBody `json:"updated_by,omitempty" doc:"Whoever saved it last. Missing for a text from when the thing was created, and when the account is gone."`
}

func toBody(d Document) documentBody {
	body := documentBody{Version: d.Version, SchemaVersion: d.SchemaVersion, Content: []any{}}
	if err := json.Unmarshal(d.Content, &body.Content); err != nil {
		panic(err) // the database only stores valid JSON
	}
	if d.Version > 0 {
		at := d.UpdatedAt.UTC()
		body.UpdatedAt = &at
	}
	if d.UpdatedBy != nil {
		body.UpdatedBy = &editorBody{UserID: *d.UpdatedBy, Name: d.EditorName}
	}
	return body
}

type documentOutput struct {
	Body documentBody
}

// Path says which text a request is about.
type Path struct {
	Slug      string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	OwnerType string    `path:"owner_type" enum:"work_item,page" doc:"What the text belongs to. For a work item it is the description."`
	OwnerID   uuid.UUID `path:"owner_id" doc:"The ID of the work item or the page."`
}

type openDocumentInput struct {
	Path
	Body struct {
		SchemaVersion int `json:"schema_version" minimum:"0" doc:"The version of packages/editor-schema that the editor has."`
	}
}

type openDocumentOutput struct {
	Body openDocumentBody
}

type openDocumentBody struct {
	Token string `json:"token" doc:"Opens one connection. It is valid for 5 minutes, and a new connection needs a new one."`
	Name  string `json:"name" doc:"What the document is called on the WebSocket at /api/v1/collaboration, which speaks the protocol of Hocuspocus."`
	Mode  string `json:"mode" enum:"read,write" doc:"With read, nothing that the client changes is taken."`
}

type saveDocumentInput struct {
	Path
	Body struct {
		Version       int32 `json:"version" minimum:"0" doc:"The version that the text is based on."`
		SchemaVersion int32 `json:"schema_version" minimum:"0" doc:"The version of packages/editor-schema that the editor has."`
		Content       []any `json:"content" nullable:"false" doc:"The whole text: BlockNote blocks, as packages/editor-schema/schema.json describes them, up to 1 MB."`
	}
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup.
func (s *Service) Register(members huma.API) {
	tags := []string{"Documents"}
	huma.Register(members, huma.Operation{
		OperationID: "get-document", Method: http.MethodGet, Path: "/documents/{owner_type}/{owner_id}", Tags: tags,
		Summary: "Get a formatted text", Description: "For everyone who sees what it belongs to.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *Path) (*documentOutput, error) {
		d, err := s.get(ctx, httpapi.CurrentActor(ctx), in.OwnerType, in.OwnerID)
		if err != nil {
			return nil, err
		}
		return &documentOutput{Body: toBody(d)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "save-document", Method: http.MethodPut, Path: "/documents/{owner_type}/{owner_id}", Tags: tags,
		Summary: "Save a formatted text",
		Description: "For everyone who may change what it belongs to. If someone else has saved it since `version`, nothing changes and the " +
			"answer is 409 with the code `version_conflict`; `current` is the text as it is now. An editor with an old `schema_version` " +
			"gets 409 with the code `editor_outdated`: load the page again. Whoever has the text open sees the new one at once. While the service " +
			"for editing together does not work, no text can change, and the answer is 503. A text that can only be read gets 409 with the code `read_only`, and one that " +
			"cannot be made ready for editing `document_unreadable`.",
		// More than the text may have, so that one that is too large gets an answer that says so.
		MaxBodyBytes: 8 * maxBytes,
		Errors:       []int{http.StatusForbidden, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity, http.StatusServiceUnavailable},
	}, func(ctx context.Context, in *saveDocumentInput) (*documentOutput, error) {
		d, err := s.save(ctx, httpapi.CurrentActor(ctx), in.OwnerType, in.OwnerID, input{Version: in.Body.Version, SchemaVersion: in.Body.SchemaVersion, Blocks: in.Body.Content})
		if err != nil {
			return nil, err
		}
		return &documentOutput{Body: toBody(d)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "open-document", Method: http.MethodPost, Path: "/documents/{owner_type}/{owner_id}/open", Tags: tags,
		Summary: "Open a text for editing it together",
		Description: "For the text of a page or the description of a work item. An editor with another `schema_version` than the server gets 409 with the code " +
			"`editor_outdated`, and one that opens a text of a newer server `document_newer`. The answer is 503 with the code `collaboration_unavailable` while the service " +
			"for editing together does not work, and with `collaboration_missing` in an installation without it. The text can be read all the same.",
		Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity, http.StatusServiceUnavailable},
	}, func(ctx context.Context, in *openDocumentInput) (*openDocumentOutput, error) {
		opened, err := s.open(ctx, httpapi.CurrentUser(ctx), httpapi.CurrentActor(ctx), in.OwnerType, in.OwnerID, in.Body.SchemaVersion)
		if err != nil {
			return nil, err
		}
		mode := "read"
		if opened.Write {
			mode = "write"
		}
		return &openDocumentOutput{Body: openDocumentBody{Token: opened.Token, Name: opened.Name, Mode: mode}}, nil
	})
}
