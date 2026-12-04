package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/HyperbolicLabs/torus/internal/auth"
)

// Hooks the tests replace.
var (
	// authWait is the poll wait used by login; nil means a real timer.
	authWait func(ctx context.Context, d time.Duration) error
	// openBrowser opens link in the user's browser if this is a local
	// desktop, and reports whether it did.
	openBrowser = func(link string) bool {
		return auth.OpenBrowser(auth.BrowserCommand(runtime.GOOS, os.Getenv, exec.LookPath), link)
	}
)

// configDir is the CLI's config directory (~/.config/torus on Linux), which
// holds receipts.jsonl and credentials.json.
func configDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "torus"), nil
}

func authClient(site string) *auth.Client {
	return &auth.Client{Base: site, UserAgent: "torus/" + version, Wait: authWait}
}

// siteFlags parses the flags login, logout and whoami share. They pick the
// site the same way submitting does: --endpoint, else $TORUS_ENDPOINT (which
// install.sh sets from TORUS_SITE), else the hosted site. The site is the
// endpoint's scheme and host, so a site root works as well.
func siteFlags(fs *flag.FlagSet, args []string) (endpoint, site string, err error) {
	ep := fs.String("endpoint", envOr("TORUS_ENDPOINT", defaultEndpoint), "results API endpoint, or the site's root URL; the account is on the same site")
	if err := fs.Parse(args); err != nil {
		return "", "", err
	}
	if fs.NArg() != 0 {
		return "", "", fmt.Errorf("torus %s takes no arguments", fs.Name())
	}
	site, err = auth.SiteBase(*ep)
	return *ep, site, err
}

func loginCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	noBrowser := fs.Bool("no-browser", false, "print the sign-in link without opening a browser")
	_, site, err := siteFlags(fs, args)
	if err != nil {
		return err
	}
	dir, err := configDir()
	if err != nil {
		return err
	}
	c := authClient(site)
	host, _ := os.Hostname()
	dc, err := c.RequestCode(ctx, auth.ClientInfo{Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: version})
	if err != nil {
		return err
	}
	link := dc.VerificationURIComplete
	if link == "" {
		fmt.Fprintf(stderr, "To sign in to %s, open\n\n  %s\n\nand enter the code\n\n  %s\n\n", site, dc.VerificationURI, dc.UserCode)
		link = dc.VerificationURI
	} else {
		fmt.Fprintf(stderr, "To sign in to %s, open\n\n  %s\n\nand check that it shows the code\n\n  %s\n\n", site, link, dc.UserCode)
	}
	if !*noBrowser && openBrowser(link) {
		fmt.Fprintln(stderr, "opened in your browser")
	}
	fmt.Fprintln(stderr, "waiting for you to approve it (Ctrl-C to cancel)...")
	tok, err := c.Poll(ctx, dc)
	switch {
	case errors.Is(err, context.Canceled):
		return errors.New("sign-in canceled")
	case errors.Is(err, auth.ErrExpired):
		return errors.New("the code expired before it was approved; run torus login again")
	case err != nil:
		return err
	}
	if err := auth.SaveCredential(dir, site, auth.Credential{
		Token: tok.AccessToken, User: tok.User, Owner: tok.Owner, ExpiresAt: tok.ExpiresAt,
	}); err != nil {
		return fmt.Errorf("signed in, but couldn't save the token: %w", err)
	}
	fmt.Fprintf(stderr, "✓ signed in as %s (%s)\n", accountName(tok.User), tok.Owner.Name)
	fmt.Fprintf(stderr, "  results you submit to %s now belong to %s; --anonymous submits without your account\n", site, tok.Owner)
	return nil
}

func logoutCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	_, site, err := siteFlags(fs, args)
	if err != nil {
		return err
	}
	dir, err := configDir()
	if err != nil {
		return err
	}
	cred, err := auth.LoadCredential(dir, site)
	if err != nil {
		return err
	}
	if cred == nil {
		fmt.Fprintf(stderr, "not signed in to %s\n", site)
		return nil
	}
	revokeErr := authClient(site).Revoke(ctx, cred.Token)
	if _, err := auth.DeleteCredential(dir, site); err != nil {
		return err
	}
	if revokeErr != nil {
		fmt.Fprintf(stderr, "warning: couldn't revoke the token (%v)\n", revokeErr)
		fmt.Fprintf(stderr, "  it was removed from this machine; it lapses after 30 days unused, or revoke it on %s\n", site)
	}
	fmt.Fprintf(stderr, "✓ signed out of %s\n", site)
	return nil
}

func whoamiCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("whoami", flag.ContinueOnError)
	endpoint, site, err := siteFlags(fs, args)
	if err != nil {
		return err
	}
	dir, err := configDir()
	if err != nil {
		return err
	}
	cred, fromEnv, err := accountToken(dir, site)
	if err != nil {
		return err
	}
	if cred == nil {
		msg := fmt.Sprintf("not signed in to %s; run: %s", site, withEndpoint("login", endpoint))
		if others := otherSites(dir, site); len(others) > 0 {
			msg += fmt.Sprintf("\n  (signed in to %s; pick it with --endpoint)", strings.Join(others, ", "))
		}
		return errors.New(msg)
	}
	me, err := authClient(site).Me(ctx, cred.Token)
	if errors.Is(err, auth.ErrUnauthorized) {
		if fromEnv {
			return fmt.Errorf("%s does not accept the token in $TORUS_TOKEN (expired or revoked)", site)
		}
		return fmt.Errorf("your sign-in to %s has expired or was revoked; run: %s", site, withEndpoint("login", endpoint))
	}
	if err != nil {
		return err
	}
	account := accountName(cred.User)
	if account == "" || cred.User.ID != me.UserID {
		account = me.UserID
	}
	// The name the site gave at sign-in, when it is still the personal
	// account; "Personal" otherwise.
	owner := "Personal"
	if cred.Owner.Kind == "user" && cred.Owner.Name != "" && cred.User.ID == me.UserID {
		owner = cred.Owner.Name
	}
	owner += " (personal)"
	if me.Org != nil {
		owner = me.Org.Name + " (org"
		if me.Org.Role != "" {
			owner += ", " + me.Org.Role
		}
		owner += ")"
	}
	fmt.Fprintf(stdout, "site     %s\n", site)
	fmt.Fprintf(stdout, "account  %s\n", account)
	fmt.Fprintf(stdout, "owner    %s\n", owner)
	if !me.Token.ExpiresAt.IsZero() {
		fmt.Fprintf(stdout, "expires  %s (in %s)\n",
			me.Token.ExpiresAt.UTC().Format("2006-01-02 15:04 MST"), roughDuration(time.Until(me.Token.ExpiresAt)))
	}
	if fromEnv {
		fmt.Fprintln(stdout, "token    from $TORUS_TOKEN")
	}
	return nil
}

// accountToken is the token torus would submit to site with: $TORUS_TOKEN
// if set (for automation), else the stored credential. nil if neither.
func accountToken(dir, site string) (cred *auth.Credential, fromEnv bool, err error) {
	if t := os.Getenv("TORUS_TOKEN"); t != "" {
		return &auth.Credential{Token: t}, true, nil
	}
	cred, err = auth.LoadCredential(dir, site)
	return cred, false, err
}

func otherSites(dir, site string) []string {
	sites, _ := auth.Sites(dir)
	var out []string
	for _, s := range sites {
		if s != site {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func accountName(u auth.User) string {
	if u.Email != "" {
		return u.Email
	}
	return u.ID
}

func roughDuration(d time.Duration) string {
	switch {
	case d <= 0:
		return "the past"
	case d < time.Hour:
		return "under an hour"
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}
