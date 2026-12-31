package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"

	"github.com/whippet/corgi/internal/governance"
	"github.com/whippet/corgi/internal/identity"
	"github.com/whippet/corgi/internal/platform/audit"
	"github.com/whippet/corgi/internal/platform/config"
	"github.com/whippet/corgi/internal/platform/database"
	"github.com/whippet/corgi/internal/platform/explain"
)

// identifier is the contract's Identifier. The console could not address
// other values.
var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// createAdmin sets up the first superadmin. It needs only the database.
func createAdmin(ctx context.Context, args []string, out io.Writer) error {
	c, err := config.Load(nil)
	if err != nil {
		return err
	}
	q, err := parseFirstAdmin(args, c.Admin, out)
	if err != nil {
		return err
	}
	if c.Database.URL == "" {
		return errors.New("set GATEWAY_DATABASE_URL, or GATEWAY_DATABASE_HOST with NAME and USER")
	}
	pool, err := database.Open(ctx, c.Database.URL, c.Database.Tune)
	if err != nil {
		return err
	}
	defer pool.Close()
	ctx = audit.With(ctx, governance.Recorder(governance.Actor{Kind: governance.ActorSystem, ID: "create-admin"}, "createAdmin"))
	if err = identity.New(pool).CreateFirstAdmin(ctx, q); err != nil {
		return errors.New(cmp.Or(explain.Of(err).Detail, err.Error()))
	}
	_, err = fmt.Fprintf(out, "已建立 superadmin %s，工作區 %s。\n", q.User.ID, q.Workspace.ID)
	return err
}

func parseFirstAdmin(args []string, c config.Admin, out io.Writer) (identity.FirstAdmin, error) {
	fs := flag.NewFlagSet("corgi-gateway create-admin", flag.ContinueOnError)
	fs.SetOutput(out)
	user := fs.String("user", c.User, "administrator ID, GATEWAY_ADMIN_USER by default")
	login := fs.String("login", "", "login name, the ID by default")
	workspace := fs.String("workspace", "", "workspace ID (required)")
	name := fs.String("workspace-name", "", "workspace name, the ID by default")
	subject := fs.String("directory-subject", "", "DN in the company directory, for LDAP login")
	if err := fs.Parse(args); err != nil {
		return identity.FirstAdmin{}, err
	}
	if fs.NArg() != 0 || !identifier.MatchString(*user) || !identifier.MatchString(*workspace) {
		return identity.FirstAdmin{}, errors.New("--user and --workspace must be 1 to 128 letters, digits, dots, colons, dashes or underscores")
	}
	q := identity.FirstAdmin{
		User:      identity.AdminUser{ID: *user, Login: cmp.Or(*login, *user)},
		Workspace: identity.Workspace{ID: *workspace, Name: cmp.Or(*name, *workspace)}, Issuer: c.LDAP.URL,
	}
	if *subject != "" {
		q.User.Directory = subject
	}
	return q, nil
}
