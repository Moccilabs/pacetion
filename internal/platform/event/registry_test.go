package event

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// signals are types that no event has: they only tell the pages that are open.
var signals = []string{string(SessionEnded), string(LicenseChanged), string(InboxChanged), string(SubscriptionChanged), string(FavoritesChanged)}

// declared returns the value of every constant of the three types for kinds of events.
func declared(t *testing.T) (types []string) {
	t.Helper()
	files, err := parser.ParseDir(token.NewFileSet(), ".", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files["event"].Files {
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			name, ok := spec.Type.(*ast.Ident)
			if !ok || name.Name != "Type" && name.Name != "InstanceType" && name.Name != "AccountType" {
				return true
			}
			for _, value := range spec.Values {
				if literal, ok := value.(*ast.BasicLit); ok {
					text, err := strconv.Unquote(literal.Value)
					if err != nil {
						t.Fatal(err)
					}
					types = append(types, text)
				}
			}
			return true
		})
	}
	return types
}

// E16-REQ-01: whoever adds a type of event has to say whether it belongs in the audit log.
func TestEveryKindIsDecided(t *testing.T) {
	t.Parallel()
	types, kinds := declared(t), Kinds()
	if len(types) < 40 {
		t.Fatalf("found only %d types", len(types))
	}
	isSignal := func(name string) bool {
		for _, signal := range signals {
			if name == signal {
				return true
			}
		}
		return false
	}
	for _, name := range types {
		if _, decided := kinds[name]; !decided && !isSignal(name) {
			t.Errorf("nobody has decided whether %s is audited: add it to registry.go with the names of its fields, and to kinds in ee/audit/audit.go if it is", name)
		}
		delete(kinds, name)
	}
	for name := range kinds {
		t.Errorf("%s is in registry.go, but there is no such type", name)
	}
}

// secretName is the pattern of the package export for columns that are never exported.
var secretName = regexp.MustCompile(`(^|_)(hash|token|secret|password|key|link)s?(_|$)`)

// E16-REQ-08
func TestSecretFieldsAreMarked(t *testing.T) {
	t.Parallel()
	for name, kind := range Kinds() {
		for _, field := range strings.Fields(kind.Fields) {
			if secretName.MatchString(field) && !kind.IsSecret(field) {
				t.Errorf("the field %s of %s looks like a secret: name it in Secret too", field, name)
			}
		}
		for _, field := range strings.Fields(kind.Secret) {
			if !strings.Contains(" "+kind.Fields+" ", " "+field+" ") {
				t.Errorf("the secret field %s of %s is not in Fields", field, name)
			}
		}
	}
}

func TestSecretsAreTakenOut(t *testing.T) {
	t.Parallel()
	changes := map[string]Change{"password": {Old: "hunter2", New: "hunter3"}, "method": {New: "password"}, "forgotten": {New: "x"}}
	kind := accountKinds[PasswordChanged]
	if got, want := kind.recorded(changes), (map[string]Change{
		"password": {Secret: true}, "method": {New: "password"}, "forgotten": {Secret: true},
	}); !reflect.DeepEqual(got, want) {
		t.Errorf("recorded %v, want %v", got, want)
	}
	if got, want := kind.stored(changes), (map[string]Change{"password": {}, "method": {New: "password"}, "forgotten": {New: "x"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
	if changes["password"].New != "hunter3" {
		t.Error("the event of the caller has changed")
	}
}
