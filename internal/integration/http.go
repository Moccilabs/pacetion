package integration

import (
	"context"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/integration/csvfile"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// uploadTime is enough for the largest file on a slow connection.
const uploadTime = 5 * time.Minute

type importProjectBody struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Identifier string    `json:"identifier" example:"WEB"`
}

type importPersonBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

type importColumnBody struct {
	Name   string `json:"name"`
	Field  string `json:"field" enum:",title,description,status,priority,assignee,labels,due_date,estimate,cycle" doc:"What the column fills. Empty when it is ignored."`
	Sample string `json:"sample" doc:"The start of its first value, or empty."`
}

type importStatusBody struct {
	Value    string     `json:"value"`
	Rows     int        `json:"rows"`
	StatusID *uuid.UUID `json:"status_id,omitempty" doc:"The chosen status, or the one with the same name. Missing when somebody has to choose."`
}

type importCandidateBody struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
	Email  string    `json:"email"`
}

type importAssigneeBody struct {
	Value      string                `json:"value"`
	Rows       int                   `json:"rows"`
	Decided    bool                  `json:"decided" doc:"False when several people have this name and somebody has to choose."`
	Person     *importPersonBody     `json:"person,omitempty" doc:"Who gets the work items. Missing when the name is kept as text."`
	Candidates []importCandidateBody `json:"candidates" nullable:"false" doc:"Everyone with this name, if there are several."`
}

type importMappingBody struct {
	Columns       []importColumnBody   `json:"columns" nullable:"false"`
	Statuses      []importStatusBody   `json:"statuses" nullable:"false" doc:"Every value of the column with the status."`
	People        []importAssigneeBody `json:"people" nullable:"false" doc:"The names that do not lead to exactly one person, up to 100. Those that still need a decision come first."`
	PeopleTotal   int                  `json:"people_total" doc:"How many different names the column with the assignee has."`
	PeopleMatched int                  `json:"people_matched" doc:"How many of them lead to a person."`
	DateOrder     string               `json:"date_order" enum:",day_first,month_first" doc:"What comes first in dates such as 04/01/2027. Empty when it is not known or does not matter."`
	AskDateOrder  bool                 `json:"ask_date_order" doc:"Whether somebody has to say it, because no date in the column settles it."`
	Missing       []string             `json:"missing" nullable:"false" enum:"title,status_value,statuses,people,date_order" doc:"What still has to be decided before the preview. status_value means that the column has far too many different values for a status."`
}

type importBody struct {
	ID            uuid.UUID         `json:"id"`
	Project       importProjectBody `json:"project"`
	FileName      string            `json:"file_name"`
	State         string            `json:"state" enum:"draft,running,completed,failed" doc:"A draft has created nothing yet."`
	Version       int32             `json:"version" doc:"Send it along when you change the mapping or start the import."`
	RowCount      int32             `json:"row_count" doc:"Without the row that has the names of the columns."`
	CreatedCount  int32             `json:"created_count" doc:"How many work items there are until now. With left_out_count, it adds up to row_count in the end."`
	LeftOutCount  int32             `json:"left_out_count"`
	LabelCount    int32             `json:"label_count" doc:"How many labels are new."`
	TextNameCount int32             `json:"text_name_count" doc:"How many names without an account were kept as text. 0 until the end."`
	Failure       *string           `json:"failure,omitempty" enum:"access_lost,internal" doc:"Why it failed. access_lost: whoever started it may no longer import into the project."`
	CanDownload   bool              `json:"can_download" doc:"Whether there are rows that were left out and can be downloaded. They are deleted 7 days after the end."`
	CreatedAt     time.Time         `json:"created_at"`
	StartedAt     *time.Time        `json:"started_at,omitempty"`
	StartedBy     *importPersonBody `json:"started_by,omitempty"`
	FinishedAt    *time.Time        `json:"finished_at,omitempty"`
	// Later it is of no use.
	Mapping *importMappingBody `json:"mapping,omitempty" doc:"Only in a draft."`
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	at := t.UTC()
	return &at
}

func toBody(i Import) importBody {
	body := importBody{
		ID: i.ID, Project: importProjectBody{ID: i.ProjectID, Name: i.ProjectName, Identifier: i.ProjectIdentifier}, FileName: i.FileName,
		State: i.State, Version: i.Version, RowCount: i.RowCount, CreatedCount: i.CreatedCount, LeftOutCount: i.LeftOutCount,
		LabelCount: i.LabelCount, TextNameCount: i.TextNameCount, Failure: i.Failure, CanDownload: i.LeftOutCount > 0 && hasRows(i.Import),
		CreatedAt: i.CreatedAt.UTC(), StartedAt: utc(i.StartedAt), FinishedAt: utc(i.FinishedAt),
	}
	if i.StartedBy != nil {
		body.StartedBy = &importPersonBody{UserID: *i.StartedBy, Name: i.StarterName}
	}
	if i.review != nil {
		body.Mapping = i.mappingBody()
	}
	return body
}

func (i *Import) mappingBody() *importMappingBody {
	body := &importMappingBody{
		Columns: make([]importColumnBody, len(i.Columns)), Statuses: []importStatusBody{}, People: []importAssigneeBody{}, PeopleTotal: len(i.review.people),
		DateOrder: string(i.review.settled.DateOrder), AskDateOrder: i.review.askOrder, Missing: i.review.missing,
	}
	if body.Missing == nil {
		body.Missing = []string{}
	}
	for n, name := range i.Columns {
		body.Columns[n] = importColumnBody{Name: shorten(name, shownValue), Field: i.mapping.Fields[n]}
		for _, r := range i.rows {
			if sample := oneLine(r.Cells[n]); sample != "" {
				body.Columns[n].Sample = shorten(sample, shownValue)
				break
			}
		}
	}
	for _, s := range i.review.statuses {
		body.Statuses = append(body.Statuses, importStatusBody{Value: s.Value, Rows: s.Rows, StatusID: s.id})
	}
	for _, p := range i.review.people {
		if p.id != nil {
			body.PeopleMatched++
		}
		if len(p.candidates) == 1 && p.id != nil && *p.id == p.candidates[0] {
			continue
		}
		person := importAssigneeBody{Value: p.Value, Rows: p.Rows, Decided: p.decided, Candidates: []importCandidateBody{}}
		if p.id != nil {
			person.Person = &importPersonBody{UserID: *p.id, Name: i.around.names[*p.id]}
		}
		if len(p.candidates) > 1 {
			for _, id := range p.candidates {
				person.Candidates = append(person.Candidates, importCandidateBody{UserID: id, Name: i.around.names[id], Email: i.around.emails[id]})
			}
		}
		body.People = append(body.People, person)
	}
	slices.SortStableFunc(body.People, func(a, b importAssigneeBody) int {
		if a.Decided != b.Decided {
			if b.Decided {
				return -1
			}
			return 1
		}
		return len(b.Candidates) - len(a.Candidates)
	})
	body.People = body.People[:min(len(body.People), shownNames)]
	return body
}

type importOutput struct {
	Body importBody
}

type createImportInput struct {
	Slug     string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Project  string `path:"project" maxLength:"200" doc:"The ID of the project, or any identifier that it has or had."`
	FileName string `query:"file_name" maxLength:"255" example:"tasks.csv" doc:"Only shown to people."`
	RawBody  []byte `contentType:"text/csv"`
}

type oneImportInput struct {
	Slug   string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Import uuid.UUID `path:"import"`
}

type importStatusChoice struct {
	Value    string    `json:"value" maxLength:"100000"`
	StatusID uuid.UUID `json:"status_id" doc:"A status of the project."`
}

type importPersonChoice struct {
	Value  string     `json:"value" maxLength:"100000"`
	UserID *uuid.UUID `json:"user_id" doc:"Someone who can see the project. null keeps the name as text."`
}

type importMappingChange struct {
	Version   int32                `json:"version" doc:"The version that the change is based on."`
	Fields    []string             `json:"fields" nullable:"false" maxItems:"200" enum:",title,description,status,priority,assignee,labels,due_date,estimate,cycle" doc:"The field for each column, in their order. An empty text ignores a column. Only labels can come from several columns."`
	Statuses  []importStatusChoice `json:"statuses,omitempty" nullable:"false" maxItems:"100" doc:"Values without a choice get the status with the same name."`
	People    []importPersonChoice `json:"people,omitempty" nullable:"false" maxItems:"100" doc:"Earlier choices for other values stay. Values without a choice get the person with this email address or name, or stay a text."`
	DateOrder string               `json:"date_order,omitempty" enum:",day_first,month_first"`
}

type setImportMappingInput struct {
	Slug   string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Import uuid.UUID `path:"import"`
	Body   importMappingChange
}

func (b importMappingChange) mapping() mapping {
	m := mapping{Fields: b.Fields, Statuses: map[string]uuid.UUID{}, People: map[string]*uuid.UUID{}, DateOrder: csvfile.Order(b.DateOrder)}
	for _, choice := range b.Statuses {
		m.Statuses[key(choice.Value)] = choice.StatusID
	}
	for _, choice := range b.People {
		m.People[key(choice.Value)] = choice.UserID
	}
	return m
}

type previewItemBody struct {
	Row          int32             `json:"row" doc:"The number of the row in a spreadsheet."`
	Title        string            `json:"title"`
	StatusID     uuid.UUID         `json:"status_id"`
	Status       string            `json:"status" doc:"The name of the status."`
	Assignee     *importPersonBody `json:"assignee,omitempty"`
	AssigneeText string            `json:"assignee_text,omitempty" doc:"The name of someone without an account."`
	DueDate      *httpapi.Date     `json:"due_date,omitempty"`
	Labels       []string          `json:"labels" nullable:"false"`
	Cycle        string            `json:"cycle,omitempty" doc:"The name of its cycle. Missing when it gets none."`
}

type keptNameBody struct {
	Name string `json:"name"`
	Rows int    `json:"rows"`
}

type importPreviewBody struct {
	Version           int32             `json:"version"`
	Basis             string            `json:"basis" doc:"Send it along when you start the import. It says what this preview is based on."`
	RowCount          int32             `json:"row_count"`
	CreateCount       int               `json:"create_count" doc:"How many rows become work items."`
	ProblemCount      int               `json:"problem_count" doc:"How many rows are left out. list-import-problems has all of them."`
	Items             []previewItemBody `json:"items" nullable:"false" doc:"The first 5 work items."`
	NewLabels         []string          `json:"new_labels" nullable:"false" doc:"Up to 100 names."`
	NewLabelCount     int               `json:"new_label_count"`
	KeptNames         []keptNameBody    `json:"kept_names" nullable:"false" doc:"People without an account, whose names are kept as text. Up to 100."`
	KeptNameCount     int               `json:"kept_name_count"`
	UnknownCycles     []keptNameBody    `json:"unknown_cycles" nullable:"false" doc:"Names in the column with the cycle that no cycle of the project has, or only a completed one. Their rows are imported without a cycle. Up to 100."`
	UnknownCycleCount int               `json:"unknown_cycle_count"`
}

type importPreviewOutput struct {
	Body importPreviewBody
}

func toPreview(o outcome) importPreviewBody {
	body := importPreviewBody{
		Version: o.Version, Basis: o.basis, RowCount: o.RowCount, CreateCount: o.created, ProblemCount: len(o.leftOut),
		Items: []previewItemBody{}, NewLabels: []string{}, NewLabelCount: len(o.newLabels), KeptNames: []keptNameBody{}, KeptNameCount: len(o.kept),
		UnknownCycles: []keptNameBody{}, UnknownCycleCount: len(o.noCycles),
	}
	for n, item := range o.items {
		shown := previewItemBody{
			Row: o.itemRows[n].Number, Title: item.Title, StatusID: item.StatusID, Status: o.around.statuses[item.StatusID],
			AssigneeText: item.AssigneeText, DueDate: httpapi.NewDate(item.DueDate), Labels: append([]string{}, item.labels...),
		}
		if item.AssigneeID != nil {
			shown.Assignee = &importPersonBody{UserID: *item.AssigneeID, Name: o.around.names[*item.AssigneeID]}
		}
		if item.CycleID != nil {
			shown.Cycle = o.around.cycles[*item.CycleID]
		}
		body.Items = append(body.Items, shown)
	}
	body.NewLabels = append(body.NewLabels, o.newLabels[:min(len(o.newLabels), shownNames)]...)
	for _, kept := range o.kept[:min(len(o.kept), shownNames)] {
		body.KeptNames = append(body.KeptNames, keptNameBody{Name: kept.Value, Rows: kept.Rows})
	}
	for _, unknown := range o.noCycles[:min(len(o.noCycles), shownNames)] {
		body.UnknownCycles = append(body.UnknownCycles, keptNameBody{Name: unknown.Value, Rows: unknown.Rows})
	}
	return body
}

type listImportProblemsInput struct {
	Slug   string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Import uuid.UUID `path:"import"`
	After  int32     `query:"after" minimum:"0" doc:"The number of the last row on the previous page."`
	Limit  int       `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type rowProblemBody struct {
	Message string `json:"message" example:"The due date is not a date"`
	Value   string `json:"value" doc:"The start of the value, or empty."`
}

type problemRowBody struct {
	Row      int32            `json:"row" doc:"The number of the row in a spreadsheet."`
	Problems []rowProblemBody `json:"problems" nullable:"false"`
}

type problemRowsBody struct {
	Items     []problemRowBody `json:"items" nullable:"false"`
	NextAfter int32            `json:"next_after,omitempty" doc:"Missing on the last page."`
}

type problemRowsOutput struct {
	Body problemRowsBody
}

type startImportInput struct {
	Slug   string    `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Import uuid.UUID `path:"import"`
	Body   struct {
		Version int32  `json:"version" doc:"The version of the preview."`
		Basis   string `json:"basis" maxLength:"100" doc:"The basis of the preview."`
	}
}

type leftOutRowsOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	Body               []byte
}

// Register adds the operations. members is a group from workspace.Service.MemberGroup. The
// history is in readmodel.
func (s *Service) Register(members huma.API) {
	s.registerExports(members)
	tags := []string{"Imports"}
	const who = "For owners, admins and the lead of the project. "
	file := &huma.RequestBody{}
	huma.Register(members, huma.Operation{
		RequestBody: file,
		OperationID: "create-import", Method: http.MethodPost, Path: "/projects/{project}/imports", Tags: tags,
		Summary: "Upload a CSV file",
		Description: who + "The body is the file: UTF-8, up to 10 MB and 10,000 rows, separated by commas, semicolons or tabs, with the names of " +
			"the columns in the first row. The answer is a draft with a suggested mapping. It creates nothing in the project. A file that cannot " +
			"be read gives 422, and `code` says why. Drafts are deleted after 7 days.",
		DefaultStatus: http.StatusCreated, Errors: []int{http.StatusForbidden, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity},
		// More than a file may have, so that a file that is too large gets an answer that says so.
		MaxBodyBytes: httpapi.MaxUploadBytes, BodyReadTimeout: uploadTime,
	}, func(ctx context.Context, in *createImportInput) (*importOutput, error) {
		created, err := s.upload(ctx, httpapi.CurrentActor(ctx), in.Project, in.FileName, in.RawBody)
		if err != nil {
			return nil, err
		}
		return &importOutput{Body: toBody(created)}, nil
	})
	// Otherwise Huma answers an empty file, before upload can say what is wrong with it.
	file.Required = false

	huma.Register(members, huma.Operation{
		OperationID: "get-import", Method: http.MethodGet, Path: "/imports/{import}", Tags: tags,
		Summary: "Get an import", Description: who + "It shows the progress while it runs.", Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneImportInput) (*importOutput, error) {
		found, err := s.get(ctx, httpapi.CurrentActor(ctx), in.Import)
		if err != nil {
			return nil, err
		}
		return &importOutput{Body: toBody(found)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "set-import-mapping", Method: http.MethodPut, Path: "/imports/{import}/mapping", Tags: tags,
		Summary: "Say what the columns of a file mean",
		Description: who + "This replaces all earlier choices, except those for people that it does not mention. Someone or a status that the project no longer has counts as no choice. If someone " +
			"else has changed the draft since `version`, the answer is 409.",
		Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *setImportMappingInput) (*importOutput, error) {
		changed, err := s.setMapping(ctx, httpapi.CurrentActor(ctx), in.Import, in.Body.Version, in.Body.mapping())
		if err != nil {
			return nil, err
		}
		return &importOutput{Body: toBody(changed)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "preview-import", Method: http.MethodGet, Path: "/imports/{import}/preview", Tags: tags,
		Summary: "See what an import would create", Description: who + "It creates nothing. While `missing` in the mapping is not empty, the answer is 409.",
		Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *oneImportInput) (*importPreviewOutput, error) {
		found, err := s.preview(ctx, httpapi.CurrentActor(ctx), in.Import)
		if err != nil {
			return nil, err
		}
		return &importPreviewOutput{Body: toPreview(found)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-import-problems", Method: http.MethodGet, Path: "/imports/{import}/problems", Tags: tags,
		Summary: "List the rows that an import would leave out", Description: who + "Only for a draft. Later, download-left-out-rows has them.",
		Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listImportProblemsInput) (*problemRowsOutput, error) {
		found, err := s.preview(ctx, httpapi.CurrentActor(ctx), in.Import)
		if err != nil {
			return nil, err
		}
		body := problemRowsBody{Items: []problemRowBody{}}
		for _, left := range found.leftOut {
			if left.number <= in.After {
				continue
			}
			if len(body.Items) == in.Limit {
				body.NextAfter = body.Items[in.Limit-1].Row
				break
			}
			line := problemRowBody{Row: left.number}
			for _, p := range left.problems {
				line.Problems = append(line.Problems, rowProblemBody(p))
			}
			body.Items = append(body.Items, line)
		}
		return &problemRowsOutput{Body: body}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "start-import", Method: http.MethodPost, Path: "/imports/{import}/start", Tags: tags,
		Summary: "Create the work items of a preview",
		Description: who + "They are created in the background; get-import has the progress. If the project has changed since the preview in a way that " +
			"gives rows another status, assignee or cycle, the answer is 409 with the code `import_project_changed`. Starting twice starts one import.",
		DefaultStatus: http.StatusAccepted, Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *startImportInput) (*importOutput, error) {
		started, err := s.start(ctx, httpapi.CurrentActor(ctx), in.Import, in.Body.Version, in.Body.Basis)
		if err != nil {
			return nil, err
		}
		return &importOutput{Body: toBody(started)}, nil
	})

	huma.Register(members, huma.Operation{
		OperationID: "download-left-out-rows", Method: http.MethodGet, Path: "/imports/{import}/left-out-rows", Tags: tags,
		Summary: "Download the rows that were left out",
		Description: who + "A CSV file with the original columns and the reason. Values that a spreadsheet would run as a formula start with an " +
			"apostrophe, which an import removes again. The rows are deleted 7 days after the import has ended; then the answer is 410.",
		Errors: []int{http.StatusConflict, http.StatusGone, http.StatusUnprocessableEntity},
		Responses: map[string]*huma.Response{"200": {
			Description: "The file", Content: map[string]*huma.MediaType{"text/csv": {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}}},
		}},
	}, func(ctx context.Context, in *oneImportInput) (*leftOutRowsOutput, error) {
		name, file, err := s.download(ctx, httpapi.CurrentActor(ctx), in.Import)
		if err != nil {
			return nil, err
		}
		return &leftOutRowsOutput{
			ContentType: "text/csv; charset=utf-8", Body: file,
			ContentDisposition: mime.FormatMediaType("attachment", map[string]string{"filename": strings.ReplaceAll(name, "/", "-")}),
		}, nil
	})
}
