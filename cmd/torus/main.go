// Command torus benchmarks GPU hosts and fabrics and publishes the results.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/HyperbolicLabs/torus/internal/auth"
	"github.com/HyperbolicLabs/torus/internal/bench"
	"github.com/HyperbolicLabs/torus/internal/cluster"
	"github.com/HyperbolicLabs/torus/internal/collect"
	"github.com/HyperbolicLabs/torus/internal/nccl"
	"github.com/HyperbolicLabs/torus/internal/submit"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
	"github.com/HyperbolicLabs/torus/pkg/share"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// defaultEndpoint is the Hyperbolic-hosted results API. Self-hosters override
// it with --endpoint or TORUS_ENDPOINT.
const defaultEndpoint = "https://torus.hyperbolic.ai/v1/submissions"

// Where commands write; the tests capture them.
var (
	stdout io.Writer = os.Stdout
	stderr io.Writer = os.Stderr
)

const usage = `torus benchmarks GPU hosts and fabrics and shares the results.

Usage:
  torus bench [suite] [flags]   run a benchmark suite; results stay local
                                unless you pass --submit
                                --ui      print a link that shows the result
                                          and lets you publish it from the page
                                --submit  publish the result
                                suites: nccl (default)
                                multi-node: --hosts a,b | --hostfile f, or
                                discovered from an MPI hostfile
  torus submit RESULT.json      publish a result saved by an earlier run
  torus link RESULT.json        print a view link for a saved result
  torus inventory               print the host inventory as JSON
  torus login                   sign in with your Hyperbolic account; results
                                you then submit belong to it (--no-browser)
  torus logout                  revoke this machine's token and forget it
  torus whoami                  show the account results are submitted as
  torus version                 print the version

Signed in, --submit and submit publish as your account; --anonymous
publishes without it. All commands that talk to the site take --endpoint
(default $TORUS_ENDPOINT, else https://torus.hyperbolic.ai/v1/submissions).

Run "torus bench nccl -h" for flags.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := dispatch(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "torus:", err)
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errors.New("missing command")
	}
	switch args[0] {
	case "bench":
		return benchCmd(ctx, args[1:])
	case "submit":
		return submitCmd(ctx, args[1:])
	case "link":
		return linkCmd(args[1:])
	case "login":
		return loginCmd(ctx, args[1:])
	case "logout":
		return logoutCmd(ctx, args[1:])
	case "whoami":
		return whoamiCmd(ctx, args[1:])
	case "inventory":
		fs := flag.NewFlagSet("inventory", flag.ContinueOnError)
		noCPU := fs.Bool("no-cpu", false, "omit CPU model")
		noMem := fs.Bool("no-memory", false, "omit memory size")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		h, env, err := collect.Host(ctx, collect.Options{IncludeCPU: !*noCPU, IncludeMemory: !*noMem})
		if err != nil {
			return err
		}
		return writeJSON(os.Stdout, map[string]any{"host": h, "environment": env})
	case "version":
		fmt.Printf("torus %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	case "-h", "--help", "help":
		fmt.Print(usage)
		return nil
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// benchCmd dispatches to a benchmark suite. With no suite named, it runs the
// default suite so that "torus bench" alone does something useful.
func benchCmd(ctx context.Context, args []string) error {
	suite := "nccl"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		suite, args = args[0], args[1:]
	}
	switch suite {
	case "nccl":
		return benchNCCL(ctx, args)
	default:
		return fmt.Errorf("unknown suite %q (available: nccl)", suite)
	}
}

func benchNCCL(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bench nccl", flag.ContinueOnError)
	var (
		doSubmit   = fs.Bool("submit", false, "publish the result to the public results site (as your account if signed in)")
		anonymous  = fs.Bool("anonymous", false, "with --submit: publish without your account, even if signed in")
		ui         = fs.Bool("ui", false, "print a link that shows the result on the torus site without uploading it")
		jsonOut    = fs.Bool("json", false, "print the result document to stdout")
		output     = fs.String("output", "", "write the result document to this file (default: a file under the user cache dir)")
		endpoint   = fs.String("endpoint", envOr("TORUS_ENDPOINT", defaultEndpoint), "results API endpoint")
		ops        = fs.String("ops", strings.Join(nccl.Ops, ","), "comma-separated collectives to run")
		minBytes   = fs.String("min-bytes", "8", "smallest message size")
		maxBytes   = fs.String("max-bytes", "8G", "largest message size")
		iters      = fs.Int("iters", 20, "iterations per message size")
		warmup     = fs.Int("warmup", 0, "untimed iterations before each message size (default: a quarter of --iters on one host, half across hosts)")
		testsDir   = fs.String("nccl-tests-dir", "", "directory of nccl-tests binaries (or $"+nccl.EnvTestsDir+"); default: all_reduce_perf on $PATH, then common build directories")
		noCPU      = fs.Bool("no-cpu", false, "omit CPU model from the submission")
		noMem      = fs.Bool("no-memory", false, "omit memory size from the submission")
		labels     = fs.String("label", "", "comma-separated key=value labels, e.g. rack=a12 (provider and region are reserved)")
		hosts      = fs.String("hosts", "", "comma-separated hosts for a multi-node run (reached over ssh)")
		hostfile   = fs.String("hostfile", "", "OpenMPI-style hostfile for a multi-node run")
		singleNode = fs.Bool("single-node", false, "ignore any scheduler allocation and benchmark this host only")
		baseline   = fs.Bool("baseline", true, "multi-node: also run intra-node all_reduce on each host")
		sshUser    = fs.String("ssh-user", "", "multi-node: ssh user (default: from ~/.ssh/config)")
		sshPort    = fs.Int("ssh-port", 0, "multi-node: ssh port (default: from ~/.ssh/config)")
		sshKey     = fs.String("ssh-identity", "", "multi-node: ssh private key file, used like ssh -i (in addition to ~/.ssh/config and the agent)")
		verbose    = fs.Bool("v", false, "stream raw nccl-tests output")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *iters < 1 {
		return fmt.Errorf("--iters must be at least 1")
	}
	if err := v1alpha1.ValidateLabels(parseLabels(*labels)); err != nil {
		return fmt.Errorf("--label: %w", err)
	}
	var warmupIters *int // nil: nccl.DefaultWarmup
	if flagSet(fs, "warmup") {
		if *warmup < 0 {
			return fmt.Errorf("--warmup must be 0 or more")
		}
		warmupIters = warmup
	}
	logw := os.Stderr
	started := time.Now().UTC()

	sshCfg := cluster.SSH{User: *sshUser, Port: *sshPort, Identity: *sshKey}
	if err := sshCfg.Validate(); err != nil {
		return err
	}
	plan, err := cluster.Discover(ctx, cluster.Options{
		Hosts:      splitList(*hosts),
		Hostfile:   *hostfile,
		SingleNode: *singleNode,
	}, os.Getenv)
	if err != nil {
		return err
	}
	// A result can be submitted only within the schema's limits; say so
	// before the run rather than after it.
	if limit := v1alpha1.DefaultLimits.MaxHosts; *doSubmit && len(plan.Hosts) > limit {
		return fmt.Errorf("--submit: %d hosts, but a submitted result covers at most %d", len(plan.Hosts), limit)
	}
	// Likewise a credentials file that can't be read: fail now, not after
	// the run, and never fall back to submitting anonymously.
	var as *account
	if *doSubmit {
		if as, err = submitAccount(*endpoint, *anonymous); err != nil {
			return err
		}
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	sub, err := bench.NCCL(ctx, bench.NCCLOptions{
		Plan:      plan,
		Ops:       splitList(*ops),
		MinBytes:  *minBytes,
		MaxBytes:  *maxBytes,
		Iters:     *iters,
		Warmup:    warmupIters,
		TestsDir:  *testsDir,
		Collect:   collect.Options{IncludeCPU: !*noCPU, IncludeMemory: !*noMem},
		Baseline:  *baseline,
		Verbose:   *verbose,
		Log:       logw,
		RemoteBin: "/tmp/torus-" + version,
		SSH:       sshCfg,
	})
	if err != nil {
		return err
	}
	sub.APIVersion = v1alpha1.APIVersion
	sub.Kind = v1alpha1.KindNCCLResult
	sub.Metadata = v1alpha1.Metadata{
		ClientVersion: version,
		StartedAt:     started,
		FinishedAt:    time.Now().UTC(),
		Labels:        parseLabels(*labels),
	}

	if *jsonOut {
		if err := writeJSON(os.Stdout, sub); err != nil {
			return err
		}
	}
	path := *output
	if path == "" && !*jsonOut {
		path = filepath.Join(cache, "torus", "results", started.Format("20060102T150405Z")+".json")
	}
	if path != "" {
		if err := saveJSON(path, sub); err != nil {
			return err
		}
		fmt.Fprintf(logw, "\nresult saved to %s\n", path)
	}
	if *ui {
		link, err := share.PublishURL(*endpoint, sub)
		switch {
		case errors.Is(err, share.ErrTooLarge):
			// Large inventories may still fit in a display-only link.
			view, err := share.FromSubmission(sub)
			if err != nil {
				return err
			}
			link, err := share.URL(*endpoint, view)
			if err != nil {
				return err
			}
			fmt.Fprintf(logw, "\nfull result too large for a publish link; view only:\n%s\n", link)
		case err != nil:
			return err
		default:
			fmt.Fprintf(logw, "\nprivate preview (anyone with this link can read and publish the full result):\n%s\n", link)
		}
	}
	if !*doSubmit {
		if !*jsonOut {
			fmt.Fprintf(logw, "\nnot published. To publish this result:\n  %s\n", submitHint(*endpoint, path))
		}
		return nil
	}
	return publish(ctx, *endpoint, sub, as, path, logw)
}

// submitCmd publishes a result saved by an earlier run.
func submitCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("submit", flag.ContinueOnError)
	anonymous := fs.Bool("anonymous", false, "publish without your account, even if signed in")
	endpoint, sub, err := savedResult(fs, args)
	if err != nil {
		return err
	}
	as, err := submitAccount(endpoint, *anonymous)
	if err != nil {
		return err
	}
	return publish(ctx, endpoint, sub, as, fs.Arg(0), stderr)
}

// linkCmd prints a view link for a result saved by an earlier run.
func linkCmd(args []string) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	publishable := fs.Bool("publishable", false, "include the full result for publication from the preview")
	endpoint, sub, err := savedResult(fs, args)
	if err != nil {
		return err
	}
	if *publishable {
		link, err := share.PublishURL(endpoint, sub)
		if err != nil {
			return err
		}
		fmt.Println(link)
		return nil
	}
	v, err := share.FromSubmission(sub)
	if err != nil {
		return err
	}
	link, err := share.URL(endpoint, v)
	if err != nil {
		return err
	}
	fmt.Println(link)
	return nil
}

// savedResult adds --endpoint to fs, parses "[flags] RESULT.json" and reads
// the result.
func savedResult(fs *flag.FlagSet, args []string) (string, *v1alpha1.Submission, error) {
	endpoint := fs.String("endpoint", envOr("TORUS_ENDPOINT", defaultEndpoint), "results API endpoint")
	if err := fs.Parse(args); err != nil {
		return "", nil, err
	}
	if fs.NArg() != 1 {
		return "", nil, fmt.Errorf("usage: torus %s [flags] RESULT.json", fs.Name())
	}
	b, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return "", nil, err
	}
	var sub v1alpha1.Submission
	if err := json.Unmarshal(b, &sub); err != nil {
		return "", nil, fmt.Errorf("%s: %w", fs.Arg(0), err)
	}
	return *endpoint, &sub, nil
}

func saveJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := writeJSON(f, v); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// account is who a submission is made as.
type account struct {
	token   string
	owner   string // "Acme Labs (org)"; empty for $TORUS_TOKEN
	fromEnv bool   // the token is $TORUS_TOKEN
}

// submitAccount is the account a submission to endpoint goes out as: none
// with --anonymous, else $TORUS_TOKEN if set, else the credential `torus
// login` stored for the endpoint's site. nil means anonymous.
func submitAccount(endpoint string, anonymous bool) (*account, error) {
	if anonymous {
		return nil, nil
	}
	if t := os.Getenv("TORUS_TOKEN"); t != "" {
		return &account{token: t, fromEnv: true}, nil
	}
	site, err := auth.SiteBase(endpoint)
	if err != nil {
		return nil, err
	}
	dir, err := configDir()
	if err != nil {
		return nil, nil // no config dir: nothing was ever stored
	}
	cred, err := auth.LoadCredential(dir, site)
	if err != nil {
		return nil, fmt.Errorf("%w\n  fix or remove it, or pass --anonymous to submit without your account", err)
	}
	if cred == nil {
		return nil, nil
	}
	return &account{token: cred.Token, owner: cred.Owner.String()}, nil
}

// publish submits sub as as (nil: anonymously). path is where the result
// is saved, for the retry hint; it may be empty.
func publish(ctx context.Context, endpoint string, sub *v1alpha1.Submission, as *account, path string, logw io.Writer) error {
	token := ""
	if as != nil {
		token = as.token
		if as.fromEnv {
			fmt.Fprintln(logw, "submitting with the token in $TORUS_TOKEN · --anonymous to submit without it")
		} else {
			fmt.Fprintf(logw, "submitting as %s · --anonymous to submit without your account\n", as.owner)
		}
	}
	resp, err := submit.Post(ctx, endpoint, token, "torus/"+version, sub)
	if errors.Is(err, submit.ErrUnauthorized) {
		return unauthorizedError(endpoint, path, as)
	}
	if err != nil {
		return err
	}
	if resp.Owner != nil {
		fmt.Fprintf(logw, "submitted as %s: %s (%s)\n", resp.Owner, resp.URL, resp.Status)
	} else {
		fmt.Fprintf(logw, "submitted (%s): %s\n", resp.Status, resp.URL)
	}
	for _, n := range resp.Notes {
		fmt.Fprintf(logw, "  %s\n", n)
	}
	switch {
	case resp.ManageToken != "":
		if dir, err := configDir(); err == nil {
			path, err := submit.SaveReceipt(dir, submit.Receipt{
				ID: resp.ID, URL: resp.URL, ManageToken: resp.ManageToken, SubmittedAt: time.Now().UTC(),
			})
			if err == nil {
				fmt.Fprintf(logw, "manage token saved to %s (needed to delete this result)\n", path)
			}
		}
	case resp.Owner != nil:
		fmt.Fprintf(logw, "%s owns this result; manage or delete it on the website\n", resp.Owner.Name)
	default:
		fmt.Fprintf(logw, "this result was already submitted; its manage token went to the first submission\n")
	}
	return nil
}

// unauthorizedError explains a rejected account token. The result is not
// resubmitted anonymously: that is the user's call.
func unauthorizedError(endpoint, path string, as *account) error {
	retry := withEndpoint("submit --anonymous", endpoint) + " " + path
	if path == "" {
		retry = "rerun with --anonymous"
	}
	if as != nil && as.fromEnv {
		return fmt.Errorf("the site rejected the token in $TORUS_TOKEN (expired or revoked); nothing was submitted\n"+
			"  set a valid token, or submit without an account:\n    %s", retry)
	}
	return fmt.Errorf("your sign-in has expired or was revoked; nothing was submitted\n"+
		"  sign in again:  %s\n  or submit without your account:\n    %s", withEndpoint("login", endpoint), retry)
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// submitHint is the command that publishes a saved result later. It names
// the endpoint when this run used a non-default one (install.sh sets it for
// the run only), so the result goes to the same deployment.
func submitHint(endpoint, path string) string {
	return withEndpoint("submit", endpoint) + " " + path
}

// withEndpoint is "torus <command>", naming the endpoint when it isn't the
// default.
func withEndpoint(command, endpoint string) string {
	if endpoint == defaultEndpoint {
		return "torus " + command
	}
	return "torus " + command + " --endpoint " + endpoint
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func parseLabels(s string) map[string]string {
	if s == "" {
		return nil
	}
	m := map[string]string{}
	for _, kv := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m
}

// flagSet reports whether name was given on the command line.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}
