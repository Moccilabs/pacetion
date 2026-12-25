// Package archtest fails the build when code crosses the boundaries from the architecture.
package archtest

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = "github.com/Moccilabs/pacetion/"

type pkg struct {
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
	Module       *struct {
		Path, Dir string
		Main      bool
	}
}

func list(t *testing.T, args ...string) []pkg {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-json=ImportPath,Imports,TestImports,XTestImports,Module"}, args...)...)
	cmd.Dir = "../.."
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var pkgs []pkg
	for dec := json.NewDecoder(strings.NewReader(string(out))); ; {
		var p pkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return pkgs
		} else if err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, p)
	}
}

// module returns "identity" for internal/identity/store, "platform" for
// internal/platform/db, and "cmd", "ee" and so on for the rest.
func module(importPath string) string {
	path, ok := strings.CutPrefix(importPath, root)
	if !ok {
		return ""
	}
	path = strings.TrimPrefix(path, "internal/")
	name, _, _ := strings.Cut(path, "/")
	return name
}

// violation explains why from may not import to, or returns "".
func violation(from, to string) string {
	src, dst := module(from), module(to)
	switch {
	case dst == "" || src == dst || src == "cmd":
		if src == "cmd" && dst == "ee" {
			return "only files with the ee build tag may import ee (AD-7)"
		}
		return ""
	case dst == "platform" || dst == "migrations" || dst == "packages": // what the web app shares with the server
		return ""
	case src == "ee" && dst != "cmd" && dst != "web":
		return ""
	}
	return "modules reach each other through interfaces wired in cmd/pacetion (AD-3)"
}

func TestModuleBoundaries(t *testing.T) {
	t.Parallel()
	pkgs := list(t, "./...")
	if len(pkgs) < 10 {
		t.Fatalf("only %d packages found", len(pkgs))
	}
	for _, p := range pkgs {
		for _, imports := range [][]string{p.Imports, p.TestImports, p.XTestImports} {
			for _, to := range imports {
				if why := violation(p.ImportPath, to); why != "" {
					t.Errorf("%s imports %s: %s", p.ImportPath, to, why)
				}
			}
		}
	}
}

func TestViolation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		from, to string
		allowed  bool
	}{
		{"internal/workspace", "internal/identity", false},
		{"internal/workspace", "internal/identity/store", false},
		{"internal/platform/event", "internal/workspace", false},
		{"internal/workspace", "ee", false},
		{"internal/platform/db", "ee/saml", false},
		{"cmd/pacetion", "ee", false},
		{"internal/workspace", "internal/workspace/store", true},
		{"internal/workspace", "internal/platform/db", true},
		{"cmd/pacetion", "internal/identity", true},
		{"internal/document", "packages/editor-schema", true},
		{"packages/editor-schema", "internal/document", false},
		{"ee/saml", "internal/identity", true},
	} {
		if got := violation(root+tc.from, root+tc.to) == ""; got != tc.allowed {
			t.Errorf("%s -> %s: allowed = %v, want %v", tc.from, tc.to, got, tc.allowed)
		}
	}
}

var (
	licenseFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|unlicense)`)
	copyleft    = regexp.MustCompile(`(?i)GNU\s+(AFFERO\s+)?GENERAL\s+PUBLIC\s+LICENSE`)
	// The MPL only names the GPL as a license that its code may be combined with.
	mozilla = regexp.MustCompile(`(?i)^\s*Mozilla\s+Public\s+License`)
)

func isCopyleft(text string) bool { return copyleft.MatchString(text) && !mozilla.MatchString(text) }

// AD-7: the paid edition ships in the same binary, so GPL and AGPL code cannot be in it.
func TestDependencyLicenses(t *testing.T) {
	t.Parallel()
	args := []string{"-deps", "./cmd/pacetion"}
	if _, err := os.Stat("../../ee"); err == nil { // CI also tests the core with ee/ removed
		args = append([]string{"-tags", "ee"}, args...)
	}
	seen := map[string]bool{}
	for _, p := range list(t, args...) {
		if p.Module == nil || p.Module.Main || seen[p.Module.Path] {
			continue
		}
		seen[p.Module.Path] = true
		texts, err := licenses(p.Module.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(texts) == 0 {
			t.Errorf("%s has no license file", p.Module.Path)
		}
		for _, text := range texts {
			if isCopyleft(text) {
				t.Errorf("%s has a GPL or AGPL license", p.Module.Path)
			}
		}
	}
	if len(seen) < 5 {
		t.Fatalf("only %d dependencies found", len(seen))
	}
	if !isCopyleft("GNU AFFERO GENERAL PUBLIC LICENSE\nVersion 3") || !isCopyleft("GNU GENERAL PUBLIC\n LICENSE") {
		t.Error("the check does not recognize copyleft licenses")
	}
}

func licenses(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, e := range entries {
		if e.IsDir() || !licenseFile.MatchString(e.Name()) {
			continue
		}
		text, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		texts = append(texts, string(text))
	}
	return texts, nil
}
