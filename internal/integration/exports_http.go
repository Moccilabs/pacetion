package integration

import (
	"context"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

type exportBody struct {
	ID            uuid.UUID         `json:"id"`
	State         string            `json:"state" enum:"running,completed,failed,expired" doc:"Only a completed export has a file."`
	ProjectCount  int32             `json:"project_count" doc:"How many projects are in it, also private and archived ones. 0 until the end."`
	WorkItemCount int32             `json:"work_item_count" doc:"How many work items are in it, also archived ones. 0 until the end."`
	Size          int64             `json:"size" doc:"The size of the file in bytes. 0 until the end."`
	Failure       *string           `json:"failure,omitempty" enum:"disk_full,internal" doc:"Why it failed. disk_full: the server has no space left."`
	CreatedAt     time.Time         `json:"created_at"`
	RequestedBy   *importPersonBody `json:"requested_by,omitempty" doc:"Missing when the account is gone."`
	FinishedAt    *time.Time        `json:"finished_at,omitempty" doc:"Missing while it runs."`
	ExpiresAt     *time.Time        `json:"expires_at,omitempty" doc:"When the file is deleted, or was. Only for an export that has or had one."`
}

func toExportBody(e Export) exportBody {
	body := exportBody{
		ID: e.ID, State: e.State, ProjectCount: e.ProjectCount, WorkItemCount: e.ItemCount, Size: e.Size, Failure: e.Failure,
		CreatedAt: e.CreatedAt.UTC(), FinishedAt: utc(e.FinishedAt),
	}
	if e.RequestedBy != nil {
		body.RequestedBy = &importPersonBody{UserID: *e.RequestedBy, Name: e.RequesterName}
	}
	if e.State == stateCompleted {
		at := e.FinishedAt.Add(retention).UTC()
		body.ExpiresAt = &at
	}
	if exportExpired(e.Export) {
		body.State = stateExpired
	}
	return body
}

type exportOutput struct {
	Body exportBody
}

type workspaceExportInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
}

type listExportsInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Cursor string `query:"cursor" maxLength:"100" doc:"next_cursor of the previous page."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type exportListBody struct {
	Items      []exportBody `json:"items" nullable:"false"`
	NextCursor string       `json:"next_cursor,omitempty" doc:"Missing on the last page."`
}

type exportListOutput struct {
	Body exportListBody
}

type oneExportInput struct {
	Slug   string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Export uuid.UUID `path:"export"`
}

type exportProjectInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
}

// download sends a file that the browser saves and never opens, and closes it. It can go on
// after an interruption.
func download(name, contentType string, at time.Time, file io.ReadSeekCloser) *huma.StreamResponse {
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		defer file.Close()
		r, w := humachi.Unwrap(ctx)
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "", at, file)
	}}
}

func fileResponse(contentType string) map[string]*huma.Response {
	return map[string]*huma.Response{"200": {
		Description: "The file", Content: map[string]*huma.MediaType{contentType: {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}}},
	}}
}

func (s *Service) registerExports(members huma.API) {
	tags := []string{"Exports"}
	huma.Register(members, huma.Operation{
		OperationID: "create-export", Method: http.MethodPost, Path: "/exports", Tags: tags,
		Summary: "Export the whole workspace",
		Description: "For owners. A ZIP file with CSV and JSON is made in the background; list-exports has the state. It holds everything in the workspace " +
			"at one moment: also private projects, archived work items, comments and the email addresses of members. While one is being made, the answer is 409 " +
			"with the code `export_running`.",
		DefaultStatus: http.StatusAccepted, Errors: []int{http.StatusForbidden, http.StatusConflict},
	}, func(ctx context.Context, _ *workspaceExportInput) (*exportOutput, error) {
		created, err := s.requestExport(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		return &exportOutput{Body: toExportBody(created)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-exports", Method: http.MethodGet, Path: "/exports", Tags: tags,
		Summary: "List exports", Description: "For owners. The newest first. Exports without a file stay in the list.",
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listExportsInput) (*exportListOutput, error) {
		before, err := httpapi.DecodeCursor(in.Cursor)
		if err != nil {
			return nil, err
		}
		list, more, err := s.listExports(ctx, httpapi.CurrentActor(ctx), before, in.Limit)
		if err != nil {
			return nil, err
		}
		body := exportListBody{Items: make([]exportBody, len(list))}
		for n, e := range list {
			body.Items[n] = toExportBody(e)
		}
		if more {
			body.NextCursor = httpapi.EncodeCursor(list[len(list)-1].ID)
		}
		return &exportListOutput{Body: body}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "download-export", Method: http.MethodGet, Path: "/exports/{export}/file", Tags: tags,
		Summary: "Download an export",
		Description: "For everyone who is an owner now. The file is deleted 7 days after it was made; then the answer is 410. README.txt in it " +
			"explains the files.",
		Errors:    []int{http.StatusForbidden, http.StatusConflict, http.StatusGone, http.StatusUnprocessableEntity},
		Responses: fileResponse("application/zip"),
	}, func(ctx context.Context, in *oneExportInput) (*huma.StreamResponse, error) {
		e, file, err := s.openExport(ctx, httpapi.CurrentActor(ctx), in.Export)
		if err != nil {
			return nil, err
		}
		name := in.Slug + "-export-" + e.FinishedAt.UTC().Format("20060102-1504") + ".zip"
		return download(name, "application/zip", *e.FinishedAt, file), nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "export-project", Method: http.MethodGet, Path: "/projects/{project}/export", Tags: tags,
		Summary: "Download the work items of a project",
		Description: "For everyone who sees the project. A CSV file with all work items that are not archived, which create-import understands. " +
			"Assignees are email addresses, or names for guests. Values that a spreadsheet would run as a formula start with an apostrophe, " +
			"which an import removes again. An import takes up to 10,000 rows and 10 MB: split a larger file first.",
		Errors:    []int{http.StatusInsufficientStorage},
		Responses: fileResponse("text/csv"),
	}, func(ctx context.Context, in *exportProjectInput) (*huma.StreamResponse, error) {
		identifier, file, err := s.exportProject(ctx, httpapi.CurrentActor(ctx), in.Project)
		if err != nil {
			return nil, err
		}
		return download(identifier+"-work-items.csv", "text/csv; charset=utf-8", time.Time{}, file), nil
	})
}
