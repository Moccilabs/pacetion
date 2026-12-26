package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const (
	// partSize is how much of a file is in memory while it goes to S3: no part may be smaller.
	// 10,000 of them are the most, which makes 50 GB the largest file.
	partSize = 5 << 20
	// tries is how often a request is sent. People wait for the answer.
	tries = 3
)

// S3Config names a bucket on any server that speaks the S3 protocol.
type S3Config struct {
	Endpoint             *url.URL // without a path
	Region, Bucket       string
	AccessKey, SecretKey string
}

// s3Driver keeps contents in a bucket. All of them go through this process, so that access is
// checked every time.
type s3Driver struct {
	client *minio.Client
	bucket string
}

func newS3(cfg S3Config) (*s3Driver, error) {
	client, err := minio.New(cfg.Endpoint.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.Endpoint.Scheme == "https", Region: cfg.Region, MaxRetries: tries,
	})
	if err != nil {
		return nil, fmt.Errorf("prepare S3: %w", err)
	}
	return &s3Driver{client: client, bucket: cfg.Bucket}, nil
}

// check returns an error when the bucket cannot be used.
func (d *s3Driver) check(ctx context.Context) error {
	found, err := d.client.BucketExists(ctx, d.bucket)
	if err != nil {
		return explainS3(err)
	}
	if !found {
		return fmt.Errorf("%w: there is no bucket %q", ErrUnavailable, d.bucket)
	}
	return nil
}

// explainS3 tells the errors apart that need different answers.
func explainS3(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	switch response := minio.ToErrorResponse(err); {
	case response.Code == minio.NoSuchKey:
		return fs.ErrNotExist
	case response.StatusCode == http.StatusInsufficientStorage || response.Code == "QuotaExceeded":
		return fmt.Errorf("%w: %w", errFull, err)
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

func (d *s3Driver) put(ctx context.Context, name string, r io.Reader) (int64, error) {
	start := make([]byte, partSize)
	n, err := io.ReadFull(r, start)
	var body io.Reader = bytes.NewReader(start[:n])
	size := int64(n)
	switch {
	case err == io.EOF || err == io.ErrUnexpectedEOF: // that was all. A reader that broke off wraps its error.
	case err != nil:
		return 0, err
	default:
		body, size = io.MultiReader(body, r), -1
	}
	// An upload that fails is aborted by the client, also when ctx has ended.
	info, err := d.client.PutObject(ctx, d.bucket, name, body, size, minio.PutObjectOptions{ContentType: anyFile, PartSize: partSize, NumThreads: 1})
	return info.Size, explainS3(err)
}

func (d *s3Driver) open(ctx context.Context, name string) (io.ReadSeekCloser, error) {
	object, err := d.client.GetObject(ctx, d.bucket, name, minio.GetObjectOptions{})
	if err != nil {
		return nil, explainS3(err)
	}
	// Only now it asks the server.
	if _, err := object.Stat(); err != nil {
		_ = object.Close()
		err = explainS3(err)
		if errors.Is(err, fs.ErrNotExist) {
			// The answer is the same when the whole bucket is missing. Then the file is not lost.
			err = errors.Join(err, d.check(ctx))
			if errors.Is(err, ErrUnavailable) {
				return nil, fmt.Errorf("%w: %s", ErrUnavailable, err)
			}
		}
		return nil, err
	}
	return object, nil
}

func (d *s3Driver) remove(ctx context.Context, name string) error {
	if err := d.client.RemoveObject(ctx, d.bucket, name, minio.RemoveObjectOptions{}); err != nil {
		return explainS3(err)
	}
	return explainS3(d.client.RemoveIncompleteUpload(ctx, d.bucket, name))
}

// removeFolder has nothing to do: a folder is only a part of names.
func (d *s3Driver) removeFolder(string) error { return nil }

func (d *s3Driver) folders(ctx context.Context, parent string) (names []string, err error) {
	seen := map[string]bool{}
	add := func(key string) {
		name, isFolder := strings.CutSuffix(strings.TrimPrefix(key, parent+"/"), "/")
		if isFolder && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for object := range d.client.ListObjectsIter(ctx, d.bucket, minio.ListObjectsOptions{Prefix: parent + "/"}) {
		if object.Err != nil {
			return nil, explainS3(object.Err)
		}
		add(object.Key)
	}
	ctx, cancel := context.WithCancel(ctx) // ends the listing when this returns early
	defer cancel()
	for upload := range d.client.ListIncompleteUploads(ctx, d.bucket, parent+"/", true) {
		if upload.Err != nil {
			return nil, explainS3(upload.Err)
		}
		add(path.Dir(upload.Key) + "/")
	}
	return names, nil
}

func (d *s3Driver) each(ctx context.Context, folder string, fn func(names []string) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var names []string
	add := func(key string) error {
		names = append(names, key)
		if len(names) < batchSize {
			return nil
		}
		full := names
		names = nil
		return fn(full)
	}
	for object := range d.client.ListObjectsIter(ctx, d.bucket, minio.ListObjectsOptions{Prefix: folder + "/"}) {
		if object.Err != nil {
			return explainS3(object.Err)
		}
		if strings.HasSuffix(object.Key, "/") {
			continue
		}
		if err := add(object.Key); err != nil {
			return err
		}
	}
	for upload := range d.client.ListIncompleteUploads(ctx, d.bucket, folder+"/", true) {
		if upload.Err != nil {
			return explainS3(upload.Err)
		}
		if err := add(upload.Key); err != nil {
			return err
		}
	}
	if len(names) == 0 {
		return nil
	}
	return fn(names)
}
