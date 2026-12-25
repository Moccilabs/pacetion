//go:build ee

package main

import (
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"time"

	"github.com/riverqueue/river"

	"github.com/Moccilabs/pacetion/ee"
	"github.com/Moccilabs/pacetion/ee/license"
	"github.com/Moccilabs/pacetion/internal/identity"
	"github.com/Moccilabs/pacetion/internal/platform/tenancy"
)

// Files with the ee build tag are the only place in the core that may import ee. Paid modules
// are added here.
func init() {
	edition = ee.Edition
	newPaidParts = func(db *tenancy.DB, log *slog.Logger) paidParts {
		if license.AcceptsTestKeys {
			log.Warn("this build is for tests only: it accepts license keys that anyone can make")
		}
		return eeParts{license.New(db, license.Keys())}
	}
	paidUsage = license.Usage
	paidCommands["license"] = func(args []string, stdout, stderr io.Writer) error {
		err := license.Command{Stdin: os.Stdin, Stdout: stdout, Stderr: stderr, Now: time.Now, Keys: license.Keys()}.Run(args)
		if errors.Is(err, license.ErrUsage) {
			return errUsage
		}
		return err
	}
}

type eeParts struct{ *license.Service }

func (p eeParts) AddJobs(cfg *river.Config, baseURL *url.URL, mailer emailSender) error {
	return p.Service.AddJobs(cfg, identity.Directory{}, baseURL, mailer)
}
