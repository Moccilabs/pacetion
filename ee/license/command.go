package license

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/entitlement"
)

// Usage describes the command for the list of all commands.
const Usage = `
Commands for the product owner, who sells licenses:
  license keygen -private-key <file>
                            make a pair of keys. The private one goes into a new file
  license create -private-key <file> -holder <name> [-until 2027-12-24]
                 [-features saml,audit_log] [-register <file>]
                            print a license key, and note it in the register. It is valid
                            for a year, and for all paid features, unless you say otherwise
  license extend -private-key <file> [-until 2027-12-24] [-register <file>] <license id>
                            print a key that lets a license from the register go on
  license show <license key>
                            print what a key says, or one from the input with -

These work on the server that sells licenses, which stores every one that was paid for:
  license list [-csv]       count the active licenses, and list all of them
  license resend <license id>
                            send the newest key of a license to its buyer again
  license retry <payment id>
                            try again to make the key for a payment that got none, after you
                            have corrected the settings and started the server again
`

// ErrUsage means that the arguments make no sense. The command has already said why.
var ErrUsage = errors.New("usage")

const (
	dateFormat   = "2006-01-02"
	maxHolder    = 200
	registerName = "licenses.jsonl"
)

// Command makes and shows license keys. It needs no database: `list`, `resend` and `retry`, which
// do, are in ee/sales. Only a server that sells licenses needs the private key.
type Command struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Now            func() time.Time
	Keys           PublicKeys
}

type commandOptions struct {
	privateKey, register, holder, until, features string
}

// Run runs `pacetion license <args>`.
func (c Command) Run(args []string) error {
	if len(args) == 0 {
		return c.usage("license needs one of: keygen, create, extend, show, list, resend, retry")
	}
	flags := flag.NewFlagSet("license "+args[0], flag.ContinueOnError)
	flags.SetOutput(c.Stderr)
	flags.Usage = func() { fmt.Fprint(c.Stderr, Usage) }
	var o commandOptions
	signs := func() {
		flags.StringVar(&o.privateKey, "private-key", "", "the file with the private key")
	}
	issues := func() {
		signs()
		flags.StringVar(&o.register, "register", "", "the file that lists all licenses")
		flags.StringVar(&o.until, "until", "", "the last day")
	}
	var run func(o commandOptions, argument string) error
	argument := "" // what the command needs after the options
	switch args[0] {
	case "keygen":
		signs()
		run = c.keygen
	case "create":
		issues()
		flags.StringVar(&o.holder, "holder", "", "who the license is for")
		flags.StringVar(&o.features, "features", "", "paid features, separated by commas")
		run = c.create
	case "extend":
		issues()
		argument = "the ID of a license"
		run = c.extend
	case "show":
		argument = "a license key"
		run = c.show
	default:
		return c.usage(fmt.Sprintf("unknown command %q", "license "+args[0]))
	}
	if err := flags.Parse(args[1:]); err != nil {
		return ErrUsage
	}
	switch {
	case flags.Lookup("private-key") != nil && o.privateKey == "":
		return c.usage(flags.Name() + " needs -private-key")
	case args[0] == "create" && strings.TrimSpace(o.holder) == "":
		return c.usage("license create needs -holder")
	case argument != "" && flags.NArg() == 0:
		return c.usage(flags.Name() + " needs " + argument)
	case argument != "" && flags.NArg() > 1:
		return c.usage(fmt.Sprintf("unexpected argument %q", flags.Arg(1)))
	case argument == "" && flags.NArg() > 0:
		return c.usage(fmt.Sprintf("unexpected argument %q", flags.Arg(0)))
	}
	if o.register == "" {
		o.register = filepath.Join(filepath.Dir(o.privateKey), registerName)
	}
	return run(o, flags.Arg(0))
}

func (c Command) usage(problem string) error {
	fmt.Fprintf(c.Stderr, "%s\n%s", problem, Usage)
	return ErrUsage
}

func (c Command) keygen(o commandOptions, _ string) error {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	// Never replaces a file: without its private key, nobody can extend a license.
	if err := writeNew(o.privateKey, pem.EncodeToMemory(&pem.Block{Type: pemType, Bytes: der})); err != nil {
		return fmt.Errorf("save the private key: %w", err)
	}
	fmt.Fprintf(c.Stderr, "The private key is in %s. Keep a copy in another safe place, and never put it into a repository.\n"+
		"Add this line to officialKeys in ee/license/keys.go, and release a new version:\n", o.privateKey)
	fmt.Fprintf(c.Stdout, "%q: %q,\n", keyID(public), base64.StdEncoding.EncodeToString(public))
	return nil
}

func writeNew(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Sync(), f.Close())
}

const pemType = "PRIVATE KEY"

// readPrivateKey refuses a file that other users of the computer can read.
func readPrivateKey(path string) (ed25519.PrivateKey, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("other users can read the private key in %s: run `chmod 600` on the file, and make a new key if somebody may have copied this one", path)
	}
	content, err := io.ReadAll(io.LimitReader(f, 1<<16))
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(content)
	if block == nil || block.Type != pemType {
		return nil, fmt.Errorf("%s has no private key from `pacetion license keygen`", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, ok := parsed.(ed25519.PrivateKey)
	if err != nil || !ok {
		return nil, fmt.Errorf("%s has no Ed25519 key", path)
	}
	return key, nil
}

func (c Command) create(o commandOptions, _ string) error {
	holder := strings.TrimSpace(o.holder)
	if utf8.RuneCountInString(holder) > maxHolder || strings.ContainsFunc(holder, unicode.IsControl) {
		return fmt.Errorf("the holder must be one line of at most %d characters", maxHolder)
	}
	features, err := parseFeatures(o.features)
	if err != nil {
		return err
	}
	ends, err := c.end(o.until, time.Time{})
	if err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	return c.issue(o, "created", License{ID: id, Holder: holder, Ends: ends, Features: features})
}

func (c Command) extend(o commandOptions, argument string) error {
	id, err := uuid.Parse(argument)
	if err != nil {
		return fmt.Errorf("%q is not the ID of a license: it is in the register, and `pacetion license show` prints it", argument)
	}
	latest, err := findLicense(o.register, id)
	if err != nil {
		return err
	}
	if latest.Ends, err = c.end(o.until, latest.Ends); err != nil {
		return err
	}
	return c.issue(o, "extended", latest)
}

// end returns the last moment of a license. Without a date, it is a year after the end of the
// license before, or after today if that is over or there is none.
func (c Command) end(until string, before time.Time) (time.Time, error) {
	now := c.Now().UTC()
	end := NextEnd(now, before)
	if until != "" {
		day, err := time.Parse(dateFormat, until)
		if err != nil {
			return time.Time{}, fmt.Errorf("-until must be a date such as 2027-12-24, not %q", until)
		}
		end = lastMoment(day)
	}
	switch {
	case end.Before(now):
		return time.Time{}, errors.New("-until is in the past")
	case !end.After(before):
		return time.Time{}, fmt.Errorf("the license is already valid until %s: choose a later day", FormatDate(before))
	}
	return end, nil
}

func parseFeatures(list string) ([]entitlement.Feature, error) {
	all := entitlement.Features()
	if list == "" {
		return all, nil
	}
	var chosen []entitlement.Feature
	for name := range strings.SplitSeq(list, ",") {
		f := entitlement.Feature(strings.TrimSpace(name))
		if !slices.Contains(all, f) {
			return nil, fmt.Errorf("there is no paid feature %q: choose from %v", f, all)
		}
		if !slices.Contains(chosen, f) {
			chosen = append(chosen, f)
		}
	}
	return chosen, nil
}

// issue signs a license, notes it in the register and only then prints the key, so that there
// is no key that the register does not know.
func (c Command) issue(o commandOptions, action string, l License) error {
	private, err := readPrivateKey(o.privateKey)
	if err != nil {
		return fmt.Errorf("read the private key: %w", err)
	}
	l.Issued = c.Now().UTC().Truncate(time.Second)
	l.Product, l.KeyID = product, keyID(private.Public().(ed25519.PublicKey))
	text, err := sign(l, private)
	if err != nil {
		return err
	}
	if err := appendEntry(o.register, entry{Action: action, License: l}); err != nil {
		return fmt.Errorf("note the license in the register: %w", err)
	}
	fmt.Fprintf(c.Stderr, "License %s of %s, valid until %s. Noted in %s.\n", l.ID, l.Holder, FormatDate(l.Ends), o.register)
	if _, known := c.Keys[l.KeyID]; !known {
		fmt.Fprintf(c.Stderr, "Warning: this build does not know the public key %s, so it would refuse the license key.\n", l.KeyID)
	}
	_, err = fmt.Fprintln(c.Stdout, text)
	return err
}

func (c Command) show(_ commandOptions, text string) error {
	if text == "-" {
		content, err := io.ReadAll(io.LimitReader(c.Stdin, 2*maxKeyLength+1))
		if err != nil {
			return err
		}
		text = string(content)
	}
	l, _, err := parse(text, c.Keys)
	if err != nil {
		return err
	}
	validity := "valid until"
	if l.ended(c.Now()) {
		validity = "ended on"
	}
	names := make([]string, len(l.Features))
	for i, f := range l.Features {
		names[i] = string(f)
	}
	fmt.Fprintf(c.Stdout, "License:     %s\nHolder:      %s\nIssued:      %s\n%-12s %s\nFeatures:    %s\nSigned with: %s\n",
		l.ID, l.Holder, FormatDate(l.Issued), strings.ToUpper(validity[:1])+validity[1:]+":", FormatDate(l.Ends), strings.Join(names, ", "), l.KeyID)
	return nil
}

// entry is one line of the register, the file in which the owner sees every license.
type entry struct {
	Action string `json:"action"` // created or extended
	License
}

func appendEntry(path string, e entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	// It has the names of customers.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Sync(), f.Close())
}

// findLicense returns the latest version of a license.
func findLicense(path string, id uuid.UUID) (License, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return License{}, fmt.Errorf("read the register: %w", err)
	}
	var found License
	lines := bufio.NewScanner(bytes.NewReader(content))
	for n := 1; lines.Scan(); n++ {
		if len(bytes.TrimSpace(lines.Bytes())) == 0 {
			continue
		}
		var e entry
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			return License{}, fmt.Errorf("line %d of the register %s is damaged: %w", n, path, err)
		}
		if e.ID == id {
			found = e.License
		}
	}
	if err := lines.Err(); err != nil {
		return License{}, fmt.Errorf("read the register: %w", err)
	}
	if found.ID != id {
		return License{}, fmt.Errorf("the register %s has no license %s", path, id)
	}
	return found, nil
}
