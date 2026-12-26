//go:build !ee

package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// E14-REQ-06, AD-7: the core knows nothing of licenses, and says so the way it does about
// everything that does not exist.
func TestCoreHasNoLicense(t *testing.T) {
	t.Parallel()
	_, rafi := startWithWorkspace(t)
	for _, r := range []response{rafi.get("/api/v1/instance/license"), rafi.put("/api/v1/instance/license", object{"key": "x", "version": 0})} {
		r.want(t, http.StatusNotFound, "not_found")
	}
	rafi.post("/api/v1/sales/reports", object{}).want(t, http.StatusNotFound, "not_found")
	// E15: nor of SAML, and other sites may not post anything.
	rafi.get("/api/v1/instance/saml").want(t, http.StatusNotFound, "not_found")
	rafi.post("/api/v1/auth/saml/start", object{}).want(t, http.StatusNotFound, "not_found")
	rafi.get(acme+"/audit-log").want(t, http.StatusNotFound, "not_found")
	rafi.do(http.MethodPost, "/api/v1/auth/saml/acs", object{}, "Origin", "https://idp.example.com").want(t, http.StatusForbidden, "cross_origin_request")
	if r := rafi.get("/api/v1/instance"); r.body["edition"] != "core" {
		t.Errorf("edition = %v", r.body["edition"])
	}
	var stderr bytes.Buffer
	if err := run(t.Context(), []string{"license", "show", "x"}, io.Discard, &stderr); !errors.Is(err, errUsage) || strings.Contains(stderr.String(), "license keygen") {
		t.Errorf("license: %v, and wrote %s", err, stderr.String())
	}
	if err := run(t.Context(), []string{"openapi", "-paid"}, io.Discard, &stderr); err == nil {
		t.Error("the core describes paid operations")
	}
}
