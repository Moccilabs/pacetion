package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// errFull says that the storage has no space left. IsFull knows it too.
var errFull = errors.New("the file storage is full")

var (
	errDiskFull    = httpapi.NewProblem(http.StatusInsufficientStorage, "disk_full", "The server has no space left for this file. Ask whoever runs it to free some, then try again.")
	errStorageDown = httpapi.NewProblem(http.StatusServiceUnavailable, "storage_unavailable", "The storage for files doesn't answer. Everything else still works. Try again in a few minutes.")
	errInterrupted = httpapi.NewProblem(http.StatusBadRequest, "upload_interrupted", "The upload was interrupted. Try again.")
	errLost        = httpapi.NewProblem(http.StatusGone, "file_lost", "The content of this file is not on the server any more.")
)

// UploadErrors and DownloadErrors are the answers of Explain, for the description of an operation.
var (
	UploadErrors   = []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusServiceUnavailable, http.StatusInsufficientStorage}
	DownloadErrors = []int{http.StatusGone, http.StatusServiceUnavailable}
)

// TooLarge is the answer to a file that has more than limit bytes.
func TooLarge(limit int64) *httpapi.Problem {
	return httpapi.NewProblem(http.StatusRequestEntityTooLarge, "file_too_large", "This file is larger than "+megabytes(limit)+".")
}

func megabytes(n int64) string {
	if n%(1<<20) == 0 {
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

// Explain turns the errors of Receive and Open into answers, and logs what an admin has to know.
func Explain(ctx context.Context, err error) error {
	var tooLarge *http.MaxBytesError
	var broken *sourceError
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &tooLarge):
		return TooLarge(tooLarge.Limit)
	case errors.As(err, &broken):
		return errInterrupted
	case IsFull(err) || errors.As(err, &pgErr) && pgErr.Code == "53100":
		slog.ErrorContext(ctx, "no space left for a file", "error", err)
		return errDiskFull
	case errors.Is(err, ErrUnavailable):
		slog.ErrorContext(ctx, "the file storage failed", "error", err)
		return errStorageDown
	case errors.Is(err, fs.ErrNotExist):
		slog.ErrorContext(ctx, "the content of a file is missing", "error", err)
		return errLost
	}
	return err
}

// ExplainUpload does the same for the error of reading a body without Receive.
func ExplainUpload(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	return Explain(ctx, &sourceError{err})
}

// Upload is part of the input of an operation whose body is a file. The body is read while it
// arrives, so its size does not matter for the memory.
type Upload struct {
	r *http.Request
	w http.ResponseWriter
}

// Resolve implements huma.Resolver.
func (u *Upload) Resolve(ctx huma.Context) []error {
	u.r, u.w = humachi.Unwrap(ctx)
	return nil
}

// Body returns the body of the request. Reading more than limit bytes fails, and what the client
// says about the size is checked at once.
func (u *Upload) Body(limit int64) (io.Reader, error) {
	if u.r.ContentLength > limit {
		return nil, TooLarge(limit)
	}
	return httpapi.OpenBody(u.w, u.r, limit, uploadLimit), nil
}

// UploadBody describes the body of such an operation.
func UploadBody() *huma.RequestBody {
	return &huma.RequestBody{Required: true, Description: "The content of the file.", Content: map[string]*huma.MediaType{
		anyFile: {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
	}}
}

// FileResponse describes the answer that Send gives.
func FileResponse() map[string]*huma.Response {
	return map[string]*huma.Response{"200": {
		Description: "The content of the file", Content: map[string]*huma.MediaType{"*/*": {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}}},
	}}
}

// Send returns the answer with a file. Browsers save it and never open it, unless it is an image.
// It closes the content. keep says how long browsers may use it without asking again.
func Send(f File, content io.ReadSeekCloser, keep time.Duration) *huma.StreamResponse {
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		defer content.Close()
		r, w := humachi.Unwrap(ctx)
		// Without this the request ends once its time for reading is over, however slow the browser is.
		if err := http.NewResponseController(w).SetReadDeadline(time.Time{}); err != nil {
			slog.WarnContext(ctx.Context(), "a slow download may be cut off", "error", err)
		}
		shown, contentType := "attachment", anyFile
		if IsImage(f.ContentType) {
			shown, contentType = "inline", f.ContentType
		}
		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("Content-Disposition", mime.FormatMediaType(shown, map[string]string{"filename": f.Name}))
		h.Set("X-Content-Type-Options", "nosniff")
		// Whatever a browser makes of it, it runs nothing and loads nothing.
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if keep > 0 {
			h.Set("Cache-Control", fmt.Sprintf("private, max-age=%d, immutable", int(keep.Seconds())))
		}
		http.ServeContent(w, r, "", f.CreatedAt, content)
	}}
}
