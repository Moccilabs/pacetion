// Package webhook receives what other services report, such as a payment. It checks that a
// report is genuine, stores it once however often it is sent, and answers before anything is done
// about it: that is for a job.
package webhook

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// maxBody is for operations that set no MaxBodyBytes.
const maxBody = 256 << 10

// maxID is the longest ID that fits in the table.
const maxID = 255

// ErrRefused means that a report is not genuine, or too old. The sender gets 401.
var ErrRefused = errors.New("webhook: the report is refused")

var (
	errRefused = httpapi.NewProblem(http.StatusUnauthorized, "webhook_refused",
		"The signature of this report is missing or wrong, or the report is too old.")
	errUnreadable = httpapi.NewProblem(http.StatusUnprocessableEntity, "webhook_unreadable",
		"The report is genuine, but this server does not understand it.")
)

// Receiver knows the reports of one service.
type Receiver[Report any] struct {
	// Source names the service. It is stored, so it never changes.
	Source string
	// Open checks the signature and the time, and only then reads the report. id is the same
	// each time the service sends the report. The error wraps ErrRefused for a report that is not
	// genuine. Every other error means that a genuine report makes no sense.
	Open func(header http.Header, body []byte) (id string, report Report, err error)
	// Store saves what has to be done, usually as a job. It is called once per ID, in the
	// transaction that also saves the ID. After an error, the service may send the report again.
	Store func(ctx context.Context, tx pgx.Tx, report Report) error
}

type input struct {
	header  http.Header
	RawBody []byte // the signature is about exactly these bytes
}

// Resolve implements huma.Resolver.
func (in *input) Resolve(ctx huma.Context) []error {
	in.header = http.Header{}
	ctx.EachHeader(func(name, value string) { in.header.Add(name, value) })
	return nil
}

// Register adds the address that the service calls. op needs an ID and a path. It is not part of
// the API description, which is for clients of Pacetion.
func Register[Report any](api huma.API, db *tenancy.DB, op huma.Operation, r Receiver[Report]) {
	op.Method, op.DefaultStatus, op.Hidden = http.MethodPost, http.StatusNoContent, true
	if op.MaxBodyBytes == 0 {
		op.MaxBodyBytes = maxBody
	}
	huma.Register(api, op, func(ctx context.Context, in *input) (*struct{}, error) {
		id, report, err := r.Open(in.header, in.RawBody)
		if err == nil && (id == "" || len(id) > maxID) {
			err = fmt.Errorf("its ID has %d bytes, not 1 to %d", len(id), maxID)
		}
		if errors.Is(err, ErrRefused) {
			slog.WarnContext(ctx, "refused a report", "source", r.Source, "reason", err)
			return nil, errRefused
		}
		if err != nil {
			slog.ErrorContext(ctx, "a genuine report makes no sense", "source", r.Source, "error", err)
			return nil, errUnreadable
		}
		return nil, db.InGlobal(ctx, func(tx pgx.Tx) error {
			// The same report at the same moment waits here until the first one is stored.
			tag, err := tx.Exec(ctx, "INSERT INTO webhook_deliveries (source, id) VALUES ($1, $2) ON CONFLICT DO NOTHING", r.Source, id)
			if err != nil {
				return fmt.Errorf("store the ID of a report: %w", err)
			}
			if tag.RowsAffected() == 0 {
				return nil
			}
			return r.Store(ctx, tx, report)
		})
	})
}
