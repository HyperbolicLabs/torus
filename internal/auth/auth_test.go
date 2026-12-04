package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/HyperbolicLabs/torus/internal/auth"
	"github.com/HyperbolicLabs/torus/internal/auth/authtest"
)

// waits records the poll intervals asked for and returns at once.
type waits struct{ got []time.Duration }

func (w *waits) wait(ctx context.Context, d time.Duration) error {
	w.got = append(w.got, d)
	return ctx.Err()
}

func signIn(t *testing.T, f *authtest.Fake, w *waits) (*auth.Token, error) {
	t.Helper()
	c := &auth.Client{Base: f.URL, UserAgent: "torus/test", Wait: w.wait}
	info := auth.ClientInfo{Hostname: "gpu-07", OS: "linux", Arch: "amd64", Version: "0.9.0"}
	dc, err := c.RequestCode(context.Background(), info)
	if err != nil {
		t.Fatal(err)
	}
	if dc.UserCode != "BCDF-GHJK" || dc.VerificationURIComplete != f.URL+"/device?code=BCDF-GHJK" {
		t.Errorf("code = %+v", dc)
	}
	if got := f.Client(); got != info {
		t.Errorf("client info = %+v, want %+v", got, info)
	}
	return c.Poll(context.Background(), dc)
}

func TestLoginPendingThenSuccess(t *testing.T) {
	f := authtest.New(t)
	f.Polls = []string{"authorization_pending", "authorization_pending", "ok"}
	var w waits
	tok, err := signIn(t, f, &w)
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != f.Token || tok.Owner != f.Owner || tok.User != f.User || !tok.ExpiresAt.Equal(f.ExpiresAt) {
		t.Errorf("token = %+v", tok)
	}
	if want := []time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second}; !reflect.DeepEqual(w.got, want) {
		t.Errorf("waits = %v, want %v", w.got, want)
	}
}

func TestLoginSlowDown(t *testing.T) {
	f := authtest.New(t)
	f.Polls = []string{"authorization_pending", "slow_down", "authorization_pending", "slow_down", "ok"}
	var w waits
	if _, err := signIn(t, f, &w); err != nil {
		t.Fatal(err)
	}
	s := time.Second
	if want := []time.Duration{5 * s, 5 * s, 10 * s, 10 * s, 15 * s}; !reflect.DeepEqual(w.got, want) {
		t.Errorf("waits = %v, want %v", w.got, want)
	}
}

func TestLoginDeniedAndExpired(t *testing.T) {
	for answer, want := range map[string]error{"access_denied": auth.ErrAccessDenied, "expired_token": auth.ErrExpired} {
		f := authtest.New(t)
		f.Polls = []string{"authorization_pending", answer}
		if _, err := signIn(t, f, &waits{}); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", answer, err, want)
		}
	}
}

// An unknown error, or a status other than 200 and 400, ends the sign-in.
func TestLoginUnknownError(t *testing.T) {
	f := authtest.New(t)
	f.Polls = []string{"invalid_grant"}
	if _, err := signIn(t, f, &waits{}); err == nil {
		t.Fatal("no error")
	}
}

// The code's lifetime bounds the wait even if the site keeps saying pending.
func TestLoginHonorsExpiresIn(t *testing.T) {
	f := authtest.New(t)
	f.Polls = make([]string, 1000)
	for i := range f.Polls {
		f.Polls[i] = "authorization_pending"
	}
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	c := &auth.Client{
		Base: f.URL,
		Now:  func() time.Time { return now },
		Wait: func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil },
	}
	dc, err := c.RequestCode(context.Background(), auth.ClientInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Poll(context.Background(), dc); !errors.Is(err, auth.ErrExpired) {
		t.Fatalf("err = %v, want ErrExpired", err)
	}
	// 600 s at 5 s: 119 polls fit before the deadline.
	if polls := countPath(f.Requests(), "/v1/device/token"); polls != 119 {
		t.Errorf("polls = %d, want 119", polls)
	}
}

func TestLoginCanceled(t *testing.T) {
	f := authtest.New(t)
	f.Polls = []string{"authorization_pending", "authorization_pending", "authorization_pending"}
	ctx, cancel := context.WithCancel(context.Background())
	c := &auth.Client{Base: f.URL} // the real timer: cancel interrupts it
	dc, err := c.RequestCode(ctx, auth.ClientInfo{})
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	if _, err := c.Poll(ctx, dc); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Poll took %v after cancel", d)
	}
}

func TestMeAndRevoke(t *testing.T) {
	f := authtest.New(t)
	c := &auth.Client{Base: f.URL}
	ctx := context.Background()
	me, err := c.Me(ctx, f.Token)
	if err != nil {
		t.Fatal(err)
	}
	if me.UserID != "user_1" || me.Org == nil || me.Org.Name != "Acme Labs" || !me.Token.ExpiresAt.Equal(f.ExpiresAt) {
		t.Errorf("me = %+v", me)
	}
	if err := c.Revoke(ctx, f.Token); err != nil {
		t.Fatal(err)
	}
	if !f.Revoked(f.Token) {
		t.Error("token not revoked")
	}
	if _, err := c.Me(ctx, f.Token); !errors.Is(err, auth.ErrUnauthorized) {
		t.Errorf("Me after revoke: err = %v, want ErrUnauthorized", err)
	}
	// Revoking again: the site says 401, which counts as revoked.
	if err := c.Revoke(ctx, f.Token); err != nil {
		t.Errorf("second revoke: %v", err)
	}
}

func TestSiteBase(t *testing.T) {
	for in, want := range map[string]string{
		"https://torus.hyperbolic.ai/v1/submissions":     "https://torus.hyperbolic.ai",
		"https://torus.hyperbolic.ai":                    "https://torus.hyperbolic.ai",
		"https://Torus.Staging.Hyperbolic.ai/":           "https://torus.staging.hyperbolic.ai",
		"http://127.0.0.1:8080/v1/submissions?x=1#frag":  "http://127.0.0.1:8080",
		" https://torus.hyperbolic.ai/v1/submissions\n ": "https://torus.hyperbolic.ai",
	} {
		if got, err := auth.SiteBase(in); err != nil || got != want {
			t.Errorf("SiteBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "torus.hyperbolic.ai", "/v1/submissions"} {
		if _, err := auth.SiteBase(bad); err == nil {
			t.Errorf("SiteBase(%q): no error", bad)
		}
	}
}

func TestCredentialsFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "torus")
	prod, staging := "https://torus.hyperbolic.ai", "https://torus.staging.hyperbolic.ai"
	if c, err := auth.LoadCredential(dir, prod); c != nil || err != nil {
		t.Fatalf("empty dir: %v, %v", c, err)
	}
	p := auth.Credential{Token: "tat_prod", User: auth.User{ID: "user_1", Email: "a@b.c"}, Owner: auth.Owner{Kind: "user", Name: "Personal"}, ExpiresAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	s := auth.Credential{Token: "tat_staging", Owner: auth.Owner{Kind: "org", Name: "Acme Labs"}}
	if err := auth.SaveCredential(dir, prod, p); err != nil {
		t.Fatal(err)
	}
	if err := auth.SaveCredential(dir, staging, s); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, auth.CredentialsFile)
	assertMode(t, path, 0o600)
	assertMode(t, dir, 0o700)

	// Keyed by site, in the documented shape.
	var raw struct {
		Sites map[string]struct {
			Token     string     `json:"token"`
			User      auth.User  `json:"user"`
			Owner     auth.Owner `json:"owner"`
			ExpiresAt string     `json:"expires_at"`
		} `json:"sites"`
	}
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if raw.Sites[prod].Token != "tat_prod" || raw.Sites[prod].ExpiresAt != "2027-01-01T00:00:00Z" || raw.Sites[staging].Owner.Name != "Acme Labs" {
		t.Errorf("file = %s", b)
	}
	if got, _ := auth.LoadCredential(dir, prod); got == nil || *got != p {
		t.Errorf("prod = %+v", got)
	}

	// A loosened mode is tightened on the next write, not refused on read.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := auth.LoadCredential(dir, staging); err != nil || got == nil || got.Token != "tat_staging" {
		t.Errorf("staging = %+v, %v", got, err)
	}
	if ok, err := auth.DeleteCredential(dir, staging); !ok || err != nil {
		t.Fatalf("delete staging: %v, %v", ok, err)
	}
	assertMode(t, path, 0o600)
	if got, _ := auth.LoadCredential(dir, staging); got != nil {
		t.Error("staging still there")
	}
	if got, _ := auth.LoadCredential(dir, prod); got == nil {
		t.Error("deleting staging lost prod")
	}
	if ok, _ := auth.DeleteCredential(dir, staging); ok {
		t.Error("deleted staging twice")
	}
	// The file goes with the last credential, and no temp files are left.
	if _, err := auth.DeleteCredential(dir, prod); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left in dir: %v", entries)
	}
}

func TestBrowserCommand(t *testing.T) {
	found := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	missing := func(string) (string, error) { return "", errors.New("not found") }
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	for _, tc := range []struct {
		name   string
		goos   string
		getenv func(string) string
		look   func(string) (string, error)
		want   string
	}{
		{"macOS", "darwin", env(), found, "/usr/bin/open"},
		{"macOS over ssh", "darwin", env("SSH_CONNECTION", "10.0.0.1 22 10.0.0.2 22"), found, ""},
		{"macOS ssh tty", "darwin", env("SSH_TTY", "/dev/pts/0"), found, ""},
		{"linux X11", "linux", env("DISPLAY", ":0"), found, "/usr/bin/xdg-open"},
		{"linux wayland", "linux", env("WAYLAND_DISPLAY", "wayland-0"), found, "/usr/bin/xdg-open"},
		{"linux headless", "linux", env(), found, ""},
		{"linux X11 over ssh", "linux", env("DISPLAY", "localhost:10.0", "SSH_CONNECTION", "x"), found, ""},
		{"linux no xdg-open", "linux", env("DISPLAY", ":0"), missing, ""},
		{"windows", "windows", env(), found, ""},
	} {
		if got := auth.BrowserCommand(tc.goos, tc.getenv, tc.look); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Only web links are handed to the opener.
func TestOpenBrowserWebOnly(t *testing.T) {
	for _, link := range []string{"file:///etc/passwd", "-a Calculator", "javascript:alert(1)", ""} {
		if auth.OpenBrowser("/bin/true", link) {
			t.Errorf("opened %q", link)
		}
	}
	if !auth.OpenBrowser("/usr/bin/true", "https://torus.hyperbolic.ai/device?code=X") && !auth.OpenBrowser("/bin/true", "https://torus.hyperbolic.ai/device?code=X") {
		t.Error("didn't open an https link")
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != want {
		t.Errorf("%s: mode %v, want %v", path, fi.Mode().Perm(), want)
	}
}

func countPath(reqs []authtest.Request, path string) int {
	n := 0
	for _, r := range reqs {
		if r.Path == path {
			n++
		}
	}
	return n
}

func TestOwnerString(t *testing.T) {
	for o, want := range map[auth.Owner]string{
		{Kind: "user", Name: "Ada Lovelace"}: "Ada Lovelace (personal)",
		{Kind: "org", Name: "Acme Labs"}:     "Acme Labs (org)",
		{Name: "Acme Labs"}:                  "Acme Labs",
	} {
		if got := o.String(); got != want {
			t.Errorf("%+v.String() = %q, want %q", o, got, want)
		}
	}
}
