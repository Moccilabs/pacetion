package main

import (
	"context"
	"errors"
)

// checkCloud refuses to run the cloud on the database of an installation. Its accounts have passwords
// and its admin has rights that nobody has in the cloud, and moving them is not possible.
func (a *app) checkCloud(ctx context.Context) error {
	others, err := a.identity.HasAccountsNotFrom(ctx, a.cfg.Cloud.Issuer)
	if err != nil {
		return err
	}
	if others {
		return errors.New("cloud mode needs a database of its own: this one has accounts that did not come from this application at Clerk")
	}
	if a.paid != nil {
		licensed, err := a.paid.HasLicense(ctx)
		if err != nil {
			return err
		}
		if licensed {
			return errors.New("cloud mode and a license key exclude each other: this database belongs to an installation with a license")
		}
	}
	return nil
}
