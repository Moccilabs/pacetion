// Package s3test gives every test its own bucket on a server that is only used for tests.
package s3test

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// envURL looks like http://access:secret@127.0.0.1:7070. `make e2e-storage` starts such a server.
const envURL = "PACETION_TEST_S3_URL"

const region = "us-east-1"

// Bucket has the same fields as storage.S3Config and config.S3.
type Bucket struct {
	Endpoint             *url.URL
	Region, Bucket       string
	AccessKey, SecretKey string
}

// New returns an empty bucket. It skips the test when there is no server.
func New(t testing.TB) Bucket {
	t.Helper()
	raw := os.Getenv(envURL)
	if raw == "" {
		t.Skipf("%s is not set: `make e2e-storage` runs this test", envURL)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("%s is not a URL", envURL)
	}
	secret, _ := u.User.Password()
	b := Bucket{
		Endpoint: &url.URL{Scheme: u.Scheme, Host: u.Host}, Region: region, Bucket: "test-" + strings.ToLower(rand.Text()),
		AccessKey: u.User.Username(), SecretKey: secret,
	}
	if err := b.Client(t).MakeBucket(t.Context(), b.Bucket, minio.MakeBucketOptions{Region: region}); err != nil {
		t.Fatalf("make a bucket: %v", err)
	}
	return b
}

// Client returns a client for looking behind the back of the server.
func (b Bucket) Client(t testing.TB) *minio.Client {
	t.Helper()
	client, err := minio.New(b.Endpoint.Host, &minio.Options{
		Creds: credentials.NewStaticV4(b.AccessKey, b.SecretKey, ""), Secure: b.Endpoint.Scheme == "https", Region: b.Region,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// Names returns what is in the bucket, and what was never finished.
func (b Bucket) Names(t testing.TB) (names []string) {
	t.Helper()
	client := b.Client(t)
	for object := range client.ListObjectsIter(t.Context(), b.Bucket, minio.ListObjectsOptions{Recursive: true}) {
		if object.Err != nil {
			t.Fatal(object.Err)
		}
		names = append(names, object.Key)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for upload := range client.ListIncompleteUploads(ctx, b.Bucket, "", true) {
		if upload.Err != nil {
			t.Fatal(upload.Err)
		}
		names = append(names, upload.Key+" (unfinished)")
	}
	return names
}
