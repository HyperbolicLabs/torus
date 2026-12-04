package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HyperbolicLabs/torus/internal/auth"
	"github.com/HyperbolicLabs/torus/internal/auth/authtest"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1/schematest"
)

// cli isolates a test: its own config directory, no environment overrides,
// captured output, instant polling and a recorded browser.
type cli struct {
	t              *testing.T
	out, err       bytes.Buffer
	opened         []string
	dir            string // the config directory
	fake           *authtest.Fake
	endpoint, site string
}

func newCLI(t *testing.T) *cli {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("TORUS_TOKEN", "")
	t.Setenv("TORUS_ENDPOINT", "")
	c := &cli{t: t, fake: authtest.New(t)}
	c.endpoint = c.fake.URL + "/v1/submissions"
	c.site = c.fake.URL
	var err error
	if c.dir, err = configDir(); err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr, oldWait, oldOpen := stdout, stderr, authWait, openBrowser
	stdout, stderr = &c.out, &c.err
	authWait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	openBrowser = func(link string) bool { c.opened = append(c.opened, link); return true }
	t.Cleanup(func() { stdout, stderr, authWait, openBrowser = oldOut, oldErr, oldWait, oldOpen })
	return c
}

func (c *cli) run(args ...string) error {
	c.out.Reset()
	c.err.Reset()
	return dispatch(context.Background(), args)
}

func (c *cli) login() {
	c.t.Helper()
	if err := c.run("login", "--endpoint", c.endpoint); err != nil {
		c.t.Fatalf("login: %v\n%s", err, c.err.String())
	}
}

// resultFile writes a valid saved result and returns its path.
func (c *cli) resultFile() string {
	path := filepath.Join(c.t.TempDir(), "r.json")
	if err := os.WriteFile(path, schematest.Payload("h200-sxm-8gpu.json"), 0o600); err != nil {
		c.t.Fatal(err)
	}
	return path
}

func (c *cli) submissions() []authtest.Request {
	var out []authtest.Request
	for _, r := range c.fake.Requests() {
		if r.Path == "/v1/submissions" {
			out = append(out, r)
		}
	}
	return out
}

func TestLoginCommand(t *testing.T) {
	c := newCLI(t)
	c.fake.Polls = []string{"authorization_pending", "authorization_pending", "ok"}
	c.login()
	got := c.err.String()
	for _, want := range []string{"BCDF-GHJK", c.site + "/device?code=BCDF-GHJK", "✓ signed in as a@b.c (Acme Labs)"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, c.fake.Token) {
		t.Error("login printed the token")
	}
	if len(c.opened) != 1 || c.opened[0] != c.site+"/device?code=BCDF-GHJK" {
		t.Errorf("opened %v", c.opened)
	}
	cred, err := auth.LoadCredential(c.dir, c.site)
	if err != nil || cred == nil || cred.Token != c.fake.Token || cred.Owner.Name != "Acme Labs" || cred.User.Email != "a@b.c" {
		t.Fatalf("stored %+v, %v", cred, err)
	}
	fi, err := os.Stat(filepath.Join(c.dir, auth.CredentialsFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("credentials file: %v, %v", fi, err)
	}
	if cl := c.fake.Client(); cl.OS == "" || cl.Arch == "" || cl.Version != version {
		t.Errorf("client info = %+v", cl)
	}

	c.opened = nil
	if err := c.run("login", "--no-browser", "--endpoint", c.endpoint); err != nil {
		t.Fatal(err)
	}
	if len(c.opened) != 0 {
		t.Errorf("--no-browser opened %v", c.opened)
	}
}

func TestLoginDenied(t *testing.T) {
	c := newCLI(t)
	c.fake.Polls = []string{"access_denied"}
	if err := c.run("login", "--endpoint", c.endpoint); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Errorf("err = %v", err)
	}
	if cred, _ := auth.LoadCredential(c.dir, c.site); cred != nil {
		t.Error("stored a credential after a denied sign-in")
	}
}

func TestWhoami(t *testing.T) {
	c := newCLI(t)
	err := c.run("whoami", "--endpoint", c.endpoint)
	if err == nil || !strings.Contains(err.Error(), "not signed in") || !strings.Contains(err.Error(), "torus login --endpoint "+c.endpoint) {
		t.Errorf("signed out: err = %v", err)
	}

	c.login()
	if err := c.run("whoami", "--endpoint", c.endpoint); err != nil {
		t.Fatal(err)
	}
	got := c.out.String()
	for _, want := range []string{c.site, "a@b.c", "Acme Labs (org, admin)", "2027-01-03"} {
		if !strings.Contains(got, want) {
			t.Errorf("whoami lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, c.fake.Token) {
		t.Error("whoami printed the token")
	}

	c.fake.Revoke(c.fake.Token)
	if err := c.run("whoami", "--endpoint", c.endpoint); err == nil || !strings.Contains(err.Error(), "expired or was revoked") {
		t.Errorf("revoked: err = %v", err)
	}
}

func TestLogout(t *testing.T) {
	c := newCLI(t)
	c.login()
	if err := c.run("logout", "--endpoint", c.endpoint); err != nil {
		t.Fatal(err)
	}
	if !c.fake.Revoked(c.fake.Token) {
		t.Error("token not revoked")
	}
	if cred, _ := auth.LoadCredential(c.dir, c.site); cred != nil {
		t.Error("credential still stored")
	}
	if err := c.run("logout", "--endpoint", c.endpoint); err != nil || !strings.Contains(c.err.String(), "not signed in") {
		t.Errorf("second logout: %v, %q", err, c.err.String())
	}
}

// Offline, logout still forgets the token, and warns that it wasn't revoked.
func TestLogoutOffline(t *testing.T) {
	c := newCLI(t)
	c.login()
	c.fake.Close()
	if err := c.run("logout", "--endpoint", c.endpoint); err != nil {
		t.Fatal(err)
	}
	if cred, _ := auth.LoadCredential(c.dir, c.site); cred != nil {
		t.Error("credential still stored")
	}
	if !strings.Contains(c.err.String(), "couldn't revoke") {
		t.Errorf("no warning:\n%s", c.err.String())
	}
}

func TestSubmitSignedIn(t *testing.T) {
	c := newCLI(t)
	c.login()
	if err := c.run("submit", "--endpoint", c.endpoint, c.resultFile()); err != nil {
		t.Fatal(err)
	}
	subs := c.submissions()
	if len(subs) != 1 || subs[0].Authorization != "Bearer "+c.fake.Token {
		t.Fatalf("submissions = %+v", subs)
	}
	got := c.err.String()
	for _, want := range []string{
		"submitting as Acme Labs (org) · --anonymous to submit without your account",
		"submitted as Acme Labs (org): " + c.site + "/r/r1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, c.fake.Token) {
		t.Error("submit printed the token")
	}
	if _, err := os.Stat(filepath.Join(c.dir, "receipts.jsonl")); err == nil {
		t.Error("saved a manage-token receipt for an account-owned result")
	}
}

func TestSubmitAnonymous(t *testing.T) {
	c := newCLI(t)
	c.login()
	if err := c.run("submit", "--anonymous", "--endpoint", c.endpoint, c.resultFile()); err != nil {
		t.Fatal(err)
	}
	subs := c.submissions()
	if len(subs) != 1 || subs[0].Authorization != "" {
		t.Fatalf("submissions = %+v", subs)
	}
	if strings.Contains(c.err.String(), "submitting as") {
		t.Errorf("anonymous submit claimed an account:\n%s", c.err.String())
	}
	if _, err := os.Stat(filepath.Join(c.dir, "receipts.jsonl")); err != nil {
		t.Errorf("no receipt: %v", err)
	}
}

// A credential is only ever sent to the site it was issued by.
func TestSubmitOtherSiteIsAnonymous(t *testing.T) {
	c := newCLI(t)
	if err := auth.SaveCredential(c.dir, "https://torus.hyperbolic.ai", auth.Credential{Token: "tat_prod"}); err != nil {
		t.Fatal(err)
	}
	if err := c.run("submit", "--endpoint", c.endpoint, c.resultFile()); err != nil {
		t.Fatal(err)
	}
	if subs := c.submissions(); len(subs) != 1 || subs[0].Authorization != "" {
		t.Fatalf("submissions = %+v", subs)
	}
}

// A rejected token is reported with what to do; nothing is resubmitted
// anonymously.
func TestSubmitUnauthorized(t *testing.T) {
	c := newCLI(t)
	c.login()
	c.fake.Revoke(c.fake.Token)
	path := c.resultFile()
	err := c.run("submit", "--endpoint", c.endpoint, path)
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"expired or was revoked", "torus login --endpoint " + c.endpoint, "torus submit --anonymous --endpoint " + c.endpoint + " " + path} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
	if subs := c.submissions(); len(subs) != 1 {
		t.Errorf("%d submissions, want 1 (no anonymous retry)", len(subs))
	}
}

func TestSubmitTokenFromEnv(t *testing.T) {
	c := newCLI(t)
	t.Setenv("TORUS_TOKEN", c.fake.Token)
	if err := c.run("submit", "--endpoint", c.endpoint, c.resultFile()); err != nil {
		t.Fatal(err)
	}
	if subs := c.submissions(); len(subs) != 1 || subs[0].Authorization != "Bearer "+c.fake.Token {
		t.Fatalf("submissions = %+v", subs)
	}
	if err := c.run("submit", "--anonymous", "--endpoint", c.endpoint, c.resultFile()); err != nil {
		t.Fatal(err)
	}
	if subs := c.submissions(); len(subs) != 2 || subs[1].Authorization != "" {
		t.Fatalf("--anonymous sent $TORUS_TOKEN: %+v", subs)
	}
}

func TestWhoamiPersonal(t *testing.T) {
	c := newCLI(t)
	c.fake.Owner = auth.Owner{Kind: "user", Name: "Ada Lovelace"}
	c.fake.Org = nil
	c.login()
	if got := c.out.String() + c.err.String(); !strings.Contains(got, "Ada Lovelace (personal)") {
		t.Errorf("login output lacks the personal owner:\n%s", got)
	}
	if err := c.run("whoami", "--endpoint", c.endpoint); err != nil {
		t.Fatal(err)
	}
	if got := c.out.String(); !strings.Contains(got, "owner    Ada Lovelace (personal)") {
		t.Errorf("whoami:\n%s", got)
	}
}
