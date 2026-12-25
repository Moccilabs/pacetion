package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// client runs the PostgreSQL client programs as the owner of the tables.
type client struct {
	dbname  string // the URL without its password: other users can read process arguments
	env     []string
	secrets []string // never shown in errors
}

func newClient(ownerURL string) (client, error) {
	u, err := url.Parse(ownerURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		// The parse error can quote the URL, which contains the password.
		return client{}, errors.New("PACETION_OWNER_DATABASE_URL must look like postgres://user:password@host:5432/database")
	}
	query := u.Query()
	password := query.Get("password")
	if p, ok := u.User.Password(); ok {
		password = p
		u.User = url.User(u.User.Username())
	}
	for name := range query {
		// Pacetion's own driver accepts more settings than the client programs.
		if name == "password" || strings.HasPrefix(name, "pool_") || strings.HasSuffix(name, "_cache_capacity") || name == "default_query_exec_mode" {
			query.Del(name)
		}
	}
	// The client programs do not read + as a space. A real + is already encoded as %2B.
	u.RawQuery = strings.ReplaceAll(query.Encode(), "+", "%20")

	c := client{dbname: u.String()}
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "PACETION_") {
			c.env = append(c.env, v)
		}
	}
	if password != "" {
		c.env = append(c.env, "PGPASSWORD="+password)
		c.secrets = append(c.secrets, password)
	}
	return c, nil
}

func (c client) command(ctx context.Context, stderr *bytes.Buffer, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = c.env
	cmd.Stderr = stderr
	// Ctrl+C in a terminal goes to the whole process group. Only ctx may stop these
	// programs, so that a commit is never interrupted.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// explain adds what the program printed to its exit error.
func (c client) explain(name string, err error, stderr *bytes.Buffer) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s is not installed: the Pacetion image contains the PostgreSQL client programs", name)
	}
	text := strings.TrimSpace(stderr.String())
	const limit = 2000
	if len(text) > limit {
		text = text[:limit] + " …"
	}
	for _, secret := range c.secrets {
		text = strings.ReplaceAll(text, secret, "***")
	}
	return fmt.Errorf("%s: %w: %s", name, err, text)
}

// dump writes a consistent copy of the database to a new file.
func (c client) dump(ctx context.Context, file string) error { return c.dumpWith(ctx, file) }

// dumpToPutBack is dump for loading into the same database after emptySchema. It leaves out
// what emptySchema does not delete: what other programs keep outside the schema public.
func (c client) dumpToPutBack(ctx context.Context, pool *pgxpool.Pool, file string) error {
	rows, _ := pool.Query(ctx, `SELECT nspname::text FROM pg_namespace WHERE nspname NOT IN ('public', 'information_schema') AND nspname NOT LIKE 'pg\_%'`)
	others, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("list the schemas: %w", err)
	}
	options := []string{"--no-publications", "--no-subscriptions", "--no-large-objects"}
	for _, name := range others {
		options = append(options, "--exclude-schema="+pgx.Identifier{name}.Sanitize())
	}
	return c.dumpWith(ctx, file, options...)
}

func (c client) dumpWith(ctx context.Context, file string, options ...string) error {
	var stderr bytes.Buffer
	args := append([]string{"--format=custom", "--no-password", "--lock-wait-timeout=5min", "--file=" + file, "--dbname=" + c.dbname}, options...)
	return c.explain("pg_dump", c.command(ctx, &stderr, "pg_dump", args...).Run(), &stderr)
}

// load runs the SQL in before, everything in the dump, and the SQL in after, as one
// transaction. If it returns an error, the database has not changed.
func (c client) load(ctx context.Context, before, dump, after string) error {
	// From the COMMIT on, stopping psql would leave it open whether the data arrived.
	psqlCtx, kill := context.WithCancel(context.WithoutCancel(ctx))
	defer kill()
	keepAlive := context.AfterFunc(ctx, kill)

	var psqlErr, restoreErr bytes.Buffer
	psql := c.command(psqlCtx, &psqlErr, "psql", "--no-psqlrc", "--quiet", "--no-password",
		"--set=ON_ERROR_STOP=1", "--set=VERBOSITY=terse", "--file=-", "--dbname="+c.dbname)
	stdin, err := psql.StdinPipe()
	if err != nil {
		return err
	}
	if err := psql.Start(); err != nil {
		return c.explain("psql", err, &psqlErr)
	}
	// Without the COMMIT, the end of the input rolls everything back. So it is only sent
	// after pg_restore reported that its output is complete.
	feed := func() error {
		defer stdin.Close()
		if _, err := io.WriteString(stdin, "SET client_min_messages = warning;\nBEGIN;\n"+before+"\n"); err != nil {
			return err
		}
		restore := c.command(ctx, &restoreErr, "pg_restore", "--no-owner", "--file=-", dump)
		restore.Stdout = stdin
		if err := restore.Run(); err != nil {
			return c.explain("pg_restore", err, &restoreErr)
		}
		if !keepAlive() {
			return ctx.Err()
		}
		_, err := io.WriteString(stdin, after+"\nCOMMIT;\n")
		return err
	}
	feedErr := feed()
	if err := psql.Wait(); err != nil {
		// psql explains why it stopped reading; feedErr only says that it did.
		return c.explain("psql", err, &psqlErr)
	}
	return feedErr
}
