package cloud

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Moccilabs/pacetion/ee/billing"
	"github.com/Moccilabs/pacetion/internal/entitlement"
	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/quota"
	"github.com/Moccilabs/pacetion/internal/platform/storage"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
	"github.com/Moccilabs/pacetion/internal/platform/webhook"
)

type workspaceInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
}

type billingOutput struct {
	Body billingBody
}

type billingBody struct {
	Plan  billingPlanBody `json:"plan" doc:"What the workspace has now. It may be a plan that is no longer in plans."`
	State string          `json:"state" enum:"free,trialing,active,cancelled,past_due,ended" doc:"past_due: the last payment failed. The workspace keeps its plan until ends_at, and has the free one when that is missing. cancelled: it goes on until ends_at. ended: a subscription is over, and the workspace has the free plan."`
	// These are missing when they have no meaning in a state.
	RenewsAt    *time.Time          `json:"renews_at,omitempty" doc:"The next payment."`
	EndsAt      *time.Time          `json:"ends_at,omitempty" doc:"When the workspace gets the free plan, unless somebody pays before that."`
	TrialEndsAt *time.Time          `json:"trial_ends_at,omitempty"`
	Usage       []billingUsageBody  `json:"usage" nullable:"false"`
	Plans       []billingPlanBody   `json:"plans" nullable:"false" doc:"All plans that people can choose."`
	Waiting     *billingWaitingBody `json:"waiting,omitempty" doc:"The plan that somebody went to the payment provider for. Missing as soon as it is paid."`
	Payment     *billingPaymentBody `json:"payment,omitempty" doc:"Missing before the first payment."`
	CanPay      bool                `json:"can_pay" doc:"Whether there is a payment provider."`
}

type billingPlanBody struct {
	ID          string                `json:"id" example:"pro"`
	Name        string                `json:"name" example:"Pro"`
	Description string                `json:"description,omitempty"`
	Price       int64                 `json:"price" example:"800" doc:"For one seat and one month, in the smallest unit of the currency."`
	Currency    string                `json:"currency" example:"USD"`
	Billed      string                `json:"billed" enum:"monthly,yearly"`
	Popular     bool                  `json:"popular"`
	TrialDays   int                   `json:"trial_days" doc:"How long the first subscription of a workspace is free, or 0."`
	Limits      []billingLimitBody    `json:"limits" nullable:"false" doc:"Kinds that are missing are unlimited."`
	Features    []entitlement.Feature `json:"features" nullable:"false" doc:"Clients ignore names that they do not know."`
}

type billingLimitBody struct {
	Kind quota.Kind `json:"kind" enum:"seats,projects,storage"`
	Max  int64      `json:"max" doc:"In bytes for storage."`
}

type billingUsageBody struct {
	Kind quota.Kind `json:"kind" enum:"seats,projects,storage" doc:"seats: members who are not guests, and open invites. projects: those that are not archived."`
	Used int64      `json:"used" doc:"In bytes for storage. It can be more than the limit after a change to a smaller plan."`
	Max  *int64     `json:"max,omitempty" doc:"Missing when the plan has no limit."`
}

type billingWaitingBody struct {
	Plan  string    `json:"plan" example:"pro" doc:"The ID of the plan."`
	Since time.Time `json:"since"`
}

type billingPaymentBody struct {
	BillingEmail string           `json:"billing_email,omitempty"`
	Card         *billingCardBody `json:"card,omitempty"`
}

type billingCardBody struct {
	Brand   string `json:"brand" example:"Visa"`
	Last4   string `json:"last4" example:"4242"`
	Expires string `json:"expires,omitempty" example:"08/28"`
}

func toPlanBody(p Plan) billingPlanBody {
	body := billingPlanBody{
		ID: p.ID, Name: p.Name, Description: p.Description, Price: p.Price, Currency: p.Currency, Billed: p.Billed, Popular: p.Popular, TrialDays: p.TrialDays,
		Limits: []billingLimitBody{}, Features: append([]entitlement.Feature{}, p.Features...),
	}
	for _, kind := range quota.Kinds() {
		if most, limited := p.Limits[kind]; limited {
			body.Limits = append(body.Limits, billingLimitBody{kind, most})
		}
	}
	return body
}

func (s *Service) toBody(o overview) billingBody {
	row := o.row
	body := billingBody{Plan: toPlanBody(o.current.plan), State: stateOf(row), Usage: []billingUsageBody{}, Plans: []billingPlanBody{}, CanPay: s.Config.Provider != nil}
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		at := t.UTC()
		return &at
	}
	if lives(row.Status) {
		body.RenewsAt, body.EndsAt, body.TrialEndsAt = utc(row.RenewsAt), utc(row.CancelsAt), nil
		if row.Status == string(billing.Trialing) {
			body.TrialEndsAt = utc(row.TrialEndsAt)
		}
		if ends := graceEnds(row); ends != nil {
			body.EndsAt, body.RenewsAt = utc(ends), nil
			if !o.current.pays {
				body.EndsAt = nil // it has the free plan already
			}
		}
	}
	for _, kind := range quota.Kinds() {
		usage := billingUsageBody{Kind: kind, Used: o.usage[kind]}
		if most, limited := o.current.plan.Limits[kind]; limited {
			usage.Max = &most
		}
		body.Usage = append(body.Usage, usage)
	}
	for _, plan := range s.Config.Plans.list {
		body.Plans = append(body.Plans, toPlanBody(plan))
	}
	if row.WaitingPlan != nil {
		if _, ok := s.Config.Plans.byID(*row.WaitingPlan); ok {
			body.Waiting = &billingWaitingBody{Plan: *row.WaitingPlan, Since: row.WaitingSince.UTC()}
		}
	}
	if row.BillingEmail != "" || row.CardLast4 != "" {
		body.Payment = &billingPaymentBody{BillingEmail: row.BillingEmail}
		if row.CardLast4 != "" {
			body.Payment.Card = &billingCardBody{Brand: row.CardBrand, Last4: row.CardLast4, Expires: row.CardExpires}
		}
	}
	return body
}

type checkoutInput struct {
	Slug string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Body openCheckoutBody
}

type openCheckoutBody struct {
	Plan string `json:"plan" maxLength:"32" example:"pro" doc:"The ID of the plan. The free one opens the page that ends the subscription."`
}

type pageOutput struct {
	Body paymentPageBody
}

type paymentPageBody struct {
	URL string `json:"url" doc:"A page of the payment provider. It works for a short time, and only for this workspace."`
}

type invoicesInput struct {
	Slug   string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Cursor string `query:"cursor" maxLength:"255" doc:"The next_cursor of the page before."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"20"`
}

type invoicesOutput struct {
	Body struct {
		Items      []invoiceBody `json:"items" nullable:"false"`
		NextCursor string        `json:"next_cursor,omitempty" doc:"Missing on the last page."`
	}
}

type invoiceBody struct {
	ID          string    `json:"id"`
	Number      string    `json:"number" example:"INV-2026-09"`
	CreatedAt   time.Time `json:"created_at"`
	Description string    `json:"description"`
	Amount      int64     `json:"amount" doc:"In the smallest unit of the currency."`
	Currency    string    `json:"currency" example:"USD"`
	Status      string    `json:"status" example:"paid" doc:"paid, open, refunded or void. Clients show other names as they are."`
}

type invoiceInput struct {
	Slug    string `path:"slug" maxLength:"200" doc:"The workspace's part of the URL."`
	Invoice string `path:"invoice" maxLength:"255" doc:"The ID of the invoice."`
}

// Path is where the payment provider sends its reports, below /api/v1.
const Path = "/billing/reports"

func fileResponse(contentType string) map[string]*huma.Response {
	return map[string]*huma.Response{"200": {
		Description: "The file", Content: map[string]*huma.MediaType{contentType: {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}}},
	}}
}

// Register adds the operations. public is for everyone, and members is a group from
// workspace.Service.MemberGroup. s is nil when only the description of the API is made.
func (s *Service) Register(public, members huma.API) {
	var db *tenancy.DB
	if s != nil {
		db = s.DB
	}
	if s == nil || s.Config.Provider != nil {
		source := ""
		if s != nil {
			source = "billing:" + s.Config.Provider.Name()
		}
		webhook.Register(public, db, huma.Operation{OperationID: "receive-billing-report", Path: Path},
			webhook.Receiver[billing.CustomerReport]{Source: source, Open: s.openReport, Store: s.storeReport})
	}
	owners := huma.NewGroup(members)
	owners.UseSimpleModifier(func(op *huma.Operation) { httpapi.DescribeError(owners, op, http.StatusForbidden) })
	owners.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		actor := httpapi.CurrentActor(ctx.Context())
		if !authz.Can(actor, authz.BillingManage, authz.Resource{WorkspaceID: actor.WorkspaceID}) {
			httpapi.Forbidden().Answer(ctx)
			return
		}
		next(ctx)
	})
	tags := []string{"Billing"}
	const only = "For owners, and only in the cloud: other installations answer 404. "

	huma.Register(owners, huma.Operation{
		OperationID: "get-billing", Method: http.MethodGet, Path: "/billing", Tags: tags,
		Summary: "Get the plan of a workspace", Description: only + "What it has, what it uses, and what else there is.",
	}, func(ctx context.Context, _ *workspaceInput) (*billingOutput, error) {
		o, err := s.overview(ctx, httpapi.CurrentActor(ctx).WorkspaceID)
		if err != nil {
			return nil, err
		}
		return &billingOutput{Body: s.toBody(o)}, nil
	})
	huma.Register(owners, huma.Operation{
		OperationID: "open-checkout", Method: http.MethodPost, Path: "/billing/checkout", Tags: tags,
		Summary: "Choose another plan",
		Description: only + "Answers with a page of the payment provider. The plan changes when the provider has reported that it is paid. " +
			"409 with the code `plan_current` means that the workspace has it already, and 503 with `billing_unavailable` that the provider does not answer.",
		Errors: []int{http.StatusConflict, http.StatusUnprocessableEntity, http.StatusServiceUnavailable},
	}, func(ctx context.Context, in *checkoutInput) (*pageOutput, error) {
		address, err := s.checkout(ctx, httpapi.CurrentActor(ctx), in.Body.Plan)
		if err != nil {
			return nil, err
		}
		return &pageOutput{Body: paymentPageBody{URL: address}}, nil
	})
	huma.Register(owners, huma.Operation{
		OperationID: "cancel-checkout", Method: http.MethodDelete, Path: "/billing/checkout", Tags: tags, DefaultStatus: http.StatusNoContent,
		Summary: "Stop waiting for a payment", Description: only + "For people who come back without having paid. If they did pay, they have the plan afterwards.",
		Errors: []int{http.StatusServiceUnavailable},
	}, func(ctx context.Context, _ *workspaceInput) (*struct{}, error) {
		return nil, s.stopWaiting(ctx, httpapi.CurrentActor(ctx))
	})
	huma.Register(owners, huma.Operation{
		OperationID: "open-payment-page", Method: http.MethodPost, Path: "/billing/portal", Tags: tags,
		Summary:     "Change the payment method",
		Description: only + "Answers with a page of the payment provider, which keeps cards and addresses. Pacetion never sees them.",
		Errors:      []int{http.StatusServiceUnavailable},
	}, func(ctx context.Context, _ *workspaceInput) (*pageOutput, error) {
		address, err := s.portal(ctx, httpapi.CurrentActor(ctx))
		if err != nil {
			return nil, err
		}
		return &pageOutput{Body: paymentPageBody{URL: address}}, nil
	})
	huma.Register(owners, huma.Operation{
		OperationID: "list-invoices", Method: http.MethodGet, Path: "/billing/invoices", Tags: tags,
		Summary: "List invoices", Description: only + "They come from the payment provider, the latest first.",
		Errors: []int{http.StatusServiceUnavailable},
	}, func(ctx context.Context, in *invoicesInput) (*invoicesOutput, error) {
		list, next, err := s.invoices(ctx, httpapi.CurrentActor(ctx).WorkspaceID, in.Cursor, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &invoicesOutput{}
		out.Body.Items, out.Body.NextCursor = make([]invoiceBody, len(list)), next
		for n, i := range list {
			out.Body.Items[n] = invoiceBody{
				ID: i.ID, Number: i.Number, CreatedAt: i.At.UTC(), Description: i.Description, Amount: i.Amount, Currency: i.Currency, Status: i.Status,
			}
		}
		return out, nil
	})
	huma.Register(owners, huma.Operation{
		OperationID: "download-invoice", Method: http.MethodGet, Path: "/billing/invoices/{invoice}/file", Tags: tags,
		Summary: "Download an invoice", Description: only + "The PDF file that the payment provider has made.",
		Errors: []int{http.StatusServiceUnavailable}, Responses: fileResponse("application/pdf"),
	}, func(ctx context.Context, in *invoiceInput) (*huma.StreamResponse, error) {
		file, err := s.invoiceFile(ctx, httpapi.CurrentActor(ctx).WorkspaceID, in.Invoice)
		if err != nil {
			return nil, err
		}
		return download("application/pdf", storage.NameInFolder(in.Invoice)+".pdf", func(_ context.Context, w io.Writer) error {
			_, err := w.Write(file)
			return err
		}, s), nil
	})
	huma.Register(owners, huma.Operation{
		OperationID: "download-invoices", Method: http.MethodGet, Path: "/billing/invoices/all", Tags: tags,
		Summary: "Download all invoices", Description: only + "A ZIP file with the PDF files, at most the latest 1000.",
		Errors: []int{http.StatusServiceUnavailable}, Responses: fileResponse("application/zip"),
	}, func(ctx context.Context, in *workspaceInput) (*huma.StreamResponse, error) {
		workspaceID := httpapi.CurrentActor(ctx).WorkspaceID
		// While an error can still be the answer.
		list, err := s.allInvoices(ctx, workspaceID)
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, httpapi.NotFound()
		}
		return download("application/zip", in.Slug+"-invoices.zip", func(ctx context.Context, w io.Writer) error {
			files := zip.NewWriter(w)
			for n, i := range list {
				content, err := s.invoiceFile(ctx, workspaceID, i.ID)
				if err != nil {
					return err
				}
				entry, err := files.Create(fmt.Sprintf("%04d-%s.pdf", n+1, storage.NameInFolder(i.Number)))
				if err != nil {
					return err
				}
				if _, err := entry.Write(content); err != nil {
					return err
				}
			}
			return files.Close()
		}, s), nil
	})
}

func download(contentType, name string, write func(ctx context.Context, w io.Writer) error, s *Service) *huma.StreamResponse {
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		ctx.SetHeader("Content-Type", contentType)
		ctx.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		ctx.SetHeader("X-Content-Type-Options", "nosniff")
		if err := write(ctx.Context(), ctx.BodyWriter()); err != nil {
			s.Log.ErrorContext(ctx.Context(), "the download of invoices was interrupted", "error", err)
			// Half a file must not look like a whole one: this breaks the connection.
			panic(http.ErrAbortHandler)
		}
	}}
}
