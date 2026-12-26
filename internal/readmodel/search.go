package readmodel

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/readmodel/store"
)

type searchWorkItemsInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Search string `query:"search" required:"true" minLength:"1" maxLength:"1000" pattern:"^[^\\p{Cc}]*$" patternDescription:"text on one line" doc:"Words, a code, the beginning of a code, or a number."`
	// Only for narrowing down: the actor's scope decides what is found.
	Project string `query:"project" format:"uuid" doc:"The ID of a project, for only its work items."`
	Limit   int    `query:"limit" minimum:"1" maximum:"50" default:"10"`
}

// matchBody has the units of JavaScript strings, because the web app cuts the texts with it.
type matchBody struct {
	Start int `json:"start" doc:"Where it begins, in UTF-16 code units."`
	End   int `json:"end" doc:"Where it ends."`
}

type excerptBody struct {
	Text    string      `json:"text" doc:"Plain text, with an ellipsis where something was cut off."`
	Matches []matchBody `json:"matches" nullable:"false" doc:"The words that were searched for."`
}

type foundWorkItemBody struct {
	WorkItemRefBody
	FoundIn      string       `json:"found_in" enum:"code,title,description,comment" doc:"What the search is about: the code, the title with all words, or else where the other words are."`
	TitleMatches []matchBody  `json:"title_matches" nullable:"false" doc:"The words in the title that were searched for."`
	Excerpt      *excerptBody `json:"excerpt,omitempty" doc:"The part of the description or the comment with the words."`
}

type foundWorkItemsOutput struct {
	Body foundWorkItemsBody
}

type foundWorkItemsBody struct {
	Items   []foundWorkItemBody `json:"items" nullable:"false"`
	HasMore bool                `json:"has_more" doc:"Whether there are more hits than the limit."`
}

type listWorkItemRefsInput struct {
	Slug string      `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	ID   []uuid.UUID `query:"id" required:"true" nullable:"false" minItems:"1" maxItems:"20" doc:"The IDs of work items."`
}

func (s *Service) registerSearch(members huma.API) {
	tags := []string{"Work items"}
	huma.Register(members, huma.Operation{
		OperationID: "search-work-items", Method: http.MethodGet, Path: "/work-items/search", Tags: tags,
		Summary: "Find work items in all projects",
		Description: "In the projects that the signed-in user may see, without what is archived. A code, or a code that the work item had before, comes first; so does a number. " +
			"Then come the work items that have all the words in their title, description or comments, and the title counts most. " +
			"The end of a word may be missing. A single character only finds numbers. Of a very long text, only the first 200,000 characters are searched. " +
			"If every word is in a great many places, in about 1,000 or more, only some of them are looked at: then work items with all the words can be missing, also better ones than those in the answer.",
		Errors: []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *searchWorkItemsInput) (*foundWorkItemsOutput, error) {
		body, err := s.searchWorkItems(ctx, httpapi.CurrentActor(ctx), in)
		return &foundWorkItemsOutput{Body: body}, err
	})

	huma.Register(members, huma.Operation{
		OperationID: "list-work-item-refs", Method: http.MethodGet, Path: "/work-items/refs", Tags: tags,
		Summary:     "Get the names of some work items",
		Description: "In the order of the IDs. Those that are archived, and those that the signed-in user may not see, are missing.",
		Errors:      []int{http.StatusUnprocessableEntity},
	}, func(ctx context.Context, in *listWorkItemRefsInput) (*workItemRefsOutput, error) {
		body, err := s.listNamed(ctx, httpapi.CurrentActor(ctx), in.ID)
		return &workItemRefsOutput{Body: body}, err
	})
}

func (s *Service) listNamed(ctx context.Context, actor authz.Actor, ids []uuid.UUID) (body workItemRefsBody, err error) {
	body.Items = []WorkItemRefBody{}
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		refs, err := listRefs(ctx, store.New(tx), actor, ids)
		for _, id := range ids {
			if ref, ok := refs[id]; ok && ref.ArchivedAt == nil {
				body.Items = append(body.Items, toRef(store.ListLinkedWorkItemsRow{
					ID: ref.ID, Identifier: ref.Identifier, Number: ref.Number, Title: ref.Title,
					StatusName: ref.StatusName, StatusColor: ref.StatusColor, StatusCategory: ref.StatusCategory,
				}))
				delete(refs, id)
			}
		}
		return err
	})
	return body, err
}

// codeStart matches a number, or a code of which the end may be missing. A bare identifier is a word.
var codeStart = regexp.MustCompile(`^(?:([A-Za-z][A-Za-z0-9]{1,5})-)?([1-9][0-9]{0,8})?$`)

func (s *Service) searchWorkItems(ctx context.Context, actor authz.Actor, in *searchWorkItemsInput) (body foundWorkItemsBody, err error) {
	body.Items = []foundWorkItemBody{}
	search := strings.TrimSpace(in.Search)
	scope := authz.Scope(actor, authz.ProjectView)
	if id, err := uuid.Parse(in.Project); err == nil {
		if !scope.All && !slices.Contains(scope.Projects, id) {
			return body, nil
		}
		scope.All, scope.Projects = false, []uuid.UUID{id}
	}
	terms := searchTerms(search)
	err = s.db.InWorkspace(ctx, actor.WorkspaceID, func(tx pgx.Tx) error {
		q := store.New(tx)
		seen := map[uuid.UUID]bool{}
		// One more than people get to see, to know whether there are more.
		if parts := codeStart.FindStringSubmatch(search); parts != nil && search != "" {
			number, _ := strconv.ParseInt(parts[2], 10, 32) // 0 if there are no digits, which no work item has
			rows, err := q.FindCodes(ctx, store.FindCodesParams{
				WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: filled(scope.Projects),
				Identifier: parts[1], Digits: parts[2], Number: int32(number), MaxRows: int32(in.Limit + 1),
			})
			if err != nil {
				return err
			}
			for _, row := range rows {
				seen[row.ID] = true
				body.Items = append(body.Items, foundWorkItemBody{
					WorkItemRefBody: toRef(store.ListLinkedWorkItemsRow(row)), FoundIn: "code", TitleMatches: inUTF16(row.Title, findTerms(row.Title, terms)),
				})
			}
		}
		if len(body.Items) <= in.Limit && utf8.RuneCountInString(search) > 1 && len(terms) > 0 {
			rows, err := q.FindWords(ctx, store.FindWordsParams{
				WorkspaceID: actor.WorkspaceID, AllProjects: scope.All, Projects: filled(scope.Projects), Words: search, MaxRows: int32(in.Limit + 1),
			})
			if err != nil {
				return err
			}
			names, err := mentionedNames(ctx, q, actor, rows)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if seen[row.ID] {
					continue
				}
				item := foundWorkItemBody{
					WorkItemRefBody: toRef(store.ListLinkedWorkItemsRow{
						ID: row.ID, Identifier: row.Identifier, Number: row.Number, Title: row.Title,
						StatusName: row.StatusName, StatusColor: row.StatusColor, StatusCategory: row.StatusCategory,
					}),
					FoundIn: row.FoundIn, TitleMatches: inUTF16(row.Title, findTerms(row.Title, terms)),
				}
				switch row.FoundIn {
				case "description":
					item.Excerpt = excerptAround(row.Description, terms)
				case "comment":
					item.Excerpt = excerptAround(names.Replace(row.Comment), terms)
				}
				body.Items = append(body.Items, item)
			}
		}
		return nil
	})
	if len(body.Items) > in.Limit {
		body.Items, body.HasMore = body.Items[:in.Limit], true
	}
	return body, err
}

// mentionedNames puts the names of people into comments, where the text has their IDs.
func mentionedNames(ctx context.Context, q *store.Queries, actor authz.Actor, rows []store.FindWordsRow) (*strings.Replacer, error) {
	comments := []uuid.UUID{}
	for _, row := range rows {
		if row.CommentID != nil {
			comments = append(comments, *row.CommentID)
		}
	}
	people, err := q.ListCommentMentions(ctx, store.ListCommentMentionsParams{WorkspaceID: actor.WorkspaceID, CommentIds: comments})
	var pairs []string
	for _, person := range people {
		pairs = append(pairs, "<@"+person.UserID.String()+">", "@"+person.Name)
	}
	return strings.NewReplacer(pairs...), err
}

// The rest of this file finds the words again that PostgreSQL has found, to show where they are.

// span is a part of a text, in bytes.
type span struct {
	start, end int
	term       int
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) }

// eachWord calls found with every word of a text.
func eachWord(text string, found func(start, end int)) {
	start := -1
	for at, r := range text {
		if isWordRune(r) {
			if start < 0 {
				start = at
			}
		} else if start >= 0 {
			found(start, at)
			start = -1
		}
	}
	if start >= 0 {
		found(start, len(text))
	}
}

// searchTerms returns the different words of a search, the longest first.
func searchTerms(search string) []string {
	var terms []string
	eachWord(search, func(start, end int) {
		if term := strings.ToLower(search[start:end]); !slices.Contains(terms, term) {
			terms = append(terms, term)
		}
	})
	slices.SortStableFunc(terms, func(a, b string) int { return len(b) - len(a) })
	return terms
}

// findTerms returns where words begin with one of the terms, and marks as much of them.
func findTerms(text string, terms []string) []span {
	var spans []span
	eachWord(text, func(start, end int) {
		for n, term := range terms {
			if length, ok := beginsWith(text[start:end], term); ok {
				spans = append(spans, span{start: start, end: start + length, term: n})
				return
			}
		}
	})
	return spans
}

// beginsWith returns how much of a word is the term, whose letters are lower case. Some letters
// take more or less room in lower case.
func beginsWith(word, term string) (length int, ok bool) {
	for at, r := range word {
		if term == "" {
			if unicode.IsMark(r) {
				continue // an accent on the last letter
			}
			return at, true
		}
		lower := strings.ToLower(string(r))
		if !strings.HasPrefix(term, lower) {
			return 0, false
		}
		term = term[len(lower):]
	}
	return len(word), term == ""
}

// An excerpt has as much as fits into one line, and begins shortly before the first word.
const (
	excerptBefore = 24
	excerptLength = 120
)

// excerptAround returns the part of a text with the most of the terms.
func excerptAround(text string, terms []string) *excerptBody {
	text = strings.Join(strings.Fields(text), " ")
	spans := findTerms(text, terms)
	best, most := 0, 0
	inside := make([]int, len(terms)) // how often each term is between first and next
	different, next := 0, 0
	for first := range spans {
		for next < len(spans) && spans[next].end-spans[first].start <= excerptLength-excerptBefore {
			if inside[spans[next].term]++; inside[spans[next].term] == 1 {
				different++
			}
			next++
		}
		if different > most {
			best, most = first, different
		}
		if next == first {
			next++ // a word that is longer than an excerpt
		} else if inside[spans[first].term]--; inside[spans[first].term] == 0 {
			different--
		}
	}
	start := 0
	if len(spans) > 0 {
		start = spans[best].start
		for back := 0; start > 0 && back < excerptBefore; back++ {
			_, size := utf8.DecodeLastRuneInString(text[:start])
			start -= size
		}
		// Not in the middle of a word, unless it is the word that was found.
		if space := strings.IndexByte(text[start:spans[best].start], ' '); start > 0 && space >= 0 {
			start += space + 1
		}
	}
	end := start
	for room := excerptLength; end < len(text) && room > 0; room-- {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	part, before, after := text[start:end], "", ""
	if start > 0 {
		before = "…"
	}
	if end < len(text) {
		after = "…"
	}
	part = before + strings.TrimSpace(part) + after
	return &excerptBody{Text: part, Matches: inUTF16(part, findTerms(part, terms))}
}

// inUTF16 counts like JavaScript does.
func inUTF16(text string, spans []span) []matchBody {
	matches := make([]matchBody, len(spans))
	at, units := 0, 0
	count := func(to int) int {
		for _, r := range text[at:to] {
			units += utf16.RuneLen(r)
		}
		at = to
		return units
	}
	for n, s := range spans {
		matches[n].Start = count(s.start)
		matches[n].End = count(s.end)
	}
	return matches
}
