package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	iofs "io/fs"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/cli"
)

var (
	Version = "1.0.0"
	Commit  = "pagenest"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, nil))
}

type globalFlags struct {
	URL        string
	Token      string
	ConfigPath string
	JSON       bool
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, httpClient *http.Client) int {
	gf, rest, helpRequested, err := extractGlobalFlags(args)
	if err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 2
	}
	if helpRequested || len(rest) == 0 {
		printUsage(stdout)
		if len(rest) == 0 && !helpRequested {
			return 2
		}
		return 0
	}

	subcmd := rest[0]
	subArgs := rest[1:]

	switch subcmd {
	case "version":
		return cmdVersion(subArgs, gf, stdout)
	case "login":
		return cmdLogin(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "whoami":
		return cmdWhoAmI(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "ls":
		return cmdLs(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "mkdir":
		return cmdMkdir(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "upload":
		return cmdUpload(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "download":
		return cmdDownload(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "sync":
		return cmdSync(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "diff":
		return cmdDiff(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "pull":
		return cmdPull(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "watch":
		return cmdWatch(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "share":
		return cmdShare(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "search":
		return cmdSearch(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "rm":
		return cmdRm(ctx, subArgs, gf, stdout, stderr, httpClient)
	case "help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "Unknown command %q\n\n", subcmd)
		printUsage(stderr)
		return 2
	}
}

func extractGlobalFlags(args []string) (globalFlags, []string, bool, error) {
	var gf globalFlags
	rest := make([]string, 0, len(args))
	help := false

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			help = true
		case a == "--json":
			gf.JSON = true
		case a == "--url":
			if i+1 >= len(args) {
				return gf, nil, false, fmt.Errorf("--url requires a value")
			}
			i++
			gf.URL = args[i]
		case strings.HasPrefix(a, "--url="):
			gf.URL = strings.TrimPrefix(a, "--url=")
		case a == "--token":
			if i+1 >= len(args) {
				return gf, nil, false, fmt.Errorf("--token requires a value")
			}
			i++
			gf.Token = args[i]
		case strings.HasPrefix(a, "--token="):
			gf.Token = strings.TrimPrefix(a, "--token=")
		case a == "--config":
			if i+1 >= len(args) {
				return gf, nil, false, fmt.Errorf("--config requires a value")
			}
			i++
			gf.ConfigPath = args[i]
		case strings.HasPrefix(a, "--config="):
			gf.ConfigPath = strings.TrimPrefix(a, "--config=")
		default:
			rest = append(rest, a)
		}
	}
	return gf, rest, help, nil
}

// parseFlagsFlexible allows flags to appear before or after positional arguments.
func parseFlagsFlexible(fs *flag.FlagSet, args []string) ([]string, error) {
	var flagArgs []string
	var posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flagArgs = append(flagArgs, a)
			name := strings.TrimLeft(a, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				continue
			}
			if f := fs.Lookup(name); f != nil {
				if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
					continue
				}
				if i+1 < len(args) {
					i++
					flagArgs = append(flagArgs, args[i])
				}
			}
			continue
		}
		posArgs = append(posArgs, a)
	}
	if err := fs.Parse(flagArgs); err != nil {
		return nil, err
	}
	posArgs = append(posArgs, fs.Args()...)
	return posArgs, nil
}

func newClientFromFlags(gf globalFlags, httpClient *http.Client) (*cli.Client, cli.Settings, error) {
	settings, err := cli.ResolveSettings(gf.URL, gf.Token, gf.ConfigPath)
	if err != nil {
		return nil, settings, err
	}
	client, err := cli.NewClient(settings.URL, settings.Token, httpClient)
	return client, settings, err
}

func writeJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return 0
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintln(stderr, "Error:", err)
	return 1
}

func cmdVersion(args []string, gf globalFlags, stdout io.Writer) int {
	info := map[string]string{
		"name":    "pagenest-cli",
		"version": Version,
		"commit":  Commit,
		"license": "GPL-3.0-only",
	}
	if gf.JSON {
		return writeJSON(stdout, info)
	}
	fmt.Fprintf(stdout, "pagenest-cli %s (%s)\nPageNest Drive CLI — License: GNU GPL v3.0 (ABSOLUTELY NO WARRANTY)\n", Version, Commit)
	return 0
}

func cmdLogin(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if _, err := parseFlagsFlexible(fs, args); err != nil {
		return 2
	}

	rawURL := strings.TrimSpace(gf.URL)
	if rawURL == "" {
		rawURL = strings.TrimSpace(os.Getenv(cli.EnvURL))
	}
	rawToken := strings.TrimSpace(gf.Token)
	if rawToken == "" {
		rawToken = strings.TrimSpace(os.Getenv(cli.EnvToken))
	}
	if rawURL == "" || rawToken == "" {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli login --url https://pan.example.com --token pn_pat_..."))
	}

	client, err := cli.NewClient(rawURL, rawToken, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	who, err := client.WhoAmI(ctx)
	if err != nil {
		return fail(stderr, err)
	}
	savedPath, err := cli.SaveConfig(gf.ConfigPath, cli.Config{
		URL:   rawURL,
		Token: rawToken,
	})
	if err != nil {
		return fail(stderr, err)
	}

	if gf.JSON {
		return writeJSON(stdout, map[string]any{
			"saved":       true,
			"config_path": savedPath,
			"token_mask":  cli.MaskTokenPrefix(rawToken),
			"whoami":      who,
		})
	}
	fmt.Fprintf(stdout, "Authenticated as %s (%s) via %s\n", who.User.Nick, who.User.Email, cli.MaskTokenPrefix(rawToken))
	fmt.Fprintf(stdout, "Saved configuration to %s (0600)\n", savedPath)
	return 0
}

func cmdWhoAmI(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("whoami", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if _, err := parseFlagsFlexible(fs, args); err != nil {
		return 2
	}
	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	who, err := client.WhoAmI(ctx)
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, who)
	}
	fmt.Fprintf(stdout, "User:      %s <%s> (%s)\n", who.User.Nick, who.User.Email, who.User.ID)
	fmt.Fprintf(stdout, "AuthType:  %s\n", who.AuthType)
	if who.Token != nil {
		fmt.Fprintf(stdout, "Token:     %s (%s)\n", who.Token.Name, who.Token.TokenPrefix)
		fmt.Fprintf(stdout, "Scopes:    %s\n", strings.Join(who.Token.Scopes, ", "))
		fmt.Fprintf(stdout, "Boundary:  %s\n", who.Token.PathPrefix)
	}
	fmt.Fprintf(stdout, "Storage:   %s used / %s total (%s free)\n",
		formatBytes(who.Storage.Used), formatBytes(who.Storage.Total), formatBytes(who.Storage.Free))
	return 0
}

func cmdLs(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	remotePath := ""
	if len(pos) > 0 {
		remotePath = pos[0]
	}
	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	res, err := client.ListAll(ctx, remotePath)
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, res)
	}
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "TYPE\tSIZE\tUPDATED\tSHA256\tNAME")
	for _, it := range res.Items {
		shaShort := "-"
		if len(it.SHA256) >= 12 {
			shaShort = it.SHA256[:12]
		} else if it.SHA256 != "" {
			shaShort = it.SHA256
		}
		sizeStr := "-"
		if it.Type == "file" {
			sizeStr = fmt.Sprintf("%d", it.Size)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			it.Type, sizeStr, it.UpdatedAt.Local().Format("2006-01-02 15:04"), shaShort, it.Name)
	}
	_ = tw.Flush()
	return 0
}

func cmdMkdir(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("mkdir", flag.ContinueOnError)
	fs.SetOutput(stderr)
	parents := fs.Bool("parents", true, "create parent directories as needed")
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 1 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli mkdir <remote-path>"))
	}
	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	entry, err := client.Mkdir(ctx, pos[0], *parents)
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, entry)
	}
	fmt.Fprintf(stdout, "Created folder %s\n", entry.Path)
	return 0
}

func cmdUpload(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("upload", flag.ContinueOnError)
	fs.SetOutput(stderr)
	overwrite := fs.Bool("overwrite", false, "overwrite existing remote files")
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 2 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli upload <local-path> <remote-dir> [--overwrite]"))
	}
	localPath := pos[0]
	remoteDir := cli.NormalizeRemotePath(pos[1])

	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}

	info, err := os.Stat(localPath)
	if err != nil {
		return fail(stderr, err)
	}

	if !info.IsDir() {
		remoteTarget := cli.JoinRemotePath(remoteDir, filepath.Base(localPath))
		resp, err := client.UploadFile(ctx, localPath, remoteTarget, *overwrite)
		if err != nil {
			return fail(stderr, err)
		}
		if gf.JSON {
			return writeJSON(stdout, resp)
		}
		dedupSuffix := ""
		if resp.Deduplicated {
			dedupSuffix = " (instant deduplicated)"
		}
		fmt.Fprintf(stdout, "Uploaded %s -> %s (%d bytes)%s\n", localPath, resp.File.Path, resp.File.Size, dedupSuffix)
		return 0
	}

	var uploaded []*cli.UploadResponse
	walkErr := filepath.WalkDir(localPath, func(p string, d iofs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(localPath, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			dirTarget := remoteDir
			if relSlash != "." {
				dirTarget = cli.JoinRemotePath(remoteDir, relSlash)
			}
			_, mkErr := client.Mkdir(ctx, dirTarget, true)
			return mkErr
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fileTarget := cli.JoinRemotePath(remoteDir, relSlash)
		resp, upErr := client.UploadFile(ctx, p, fileTarget, *overwrite)
		if upErr != nil {
			return upErr
		}
		uploaded = append(uploaded, resp)
		return nil
	})
	if walkErr != nil {
		return fail(stderr, walkErr)
	}
	if gf.JSON {
		return writeJSON(stdout, map[string]any{
			"count": len(uploaded),
			"files": uploaded,
		})
	}
	fmt.Fprintf(stdout, "Uploaded %d file(s) from %s -> %s\n", len(uploaded), localPath, remoteDir)
	return 0
}

func cmdDownload(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("download", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 1 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli download <remote-path> [local-path]"))
	}
	remotePath := pos[0]
	localPath := ""
	if len(pos) > 1 {
		localPath = pos[1]
	}

	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	n, dest, err := client.Download(ctx, remotePath, localPath, stdout)
	if err != nil {
		return fail(stderr, err)
	}
	if dest != "-" {
		if gf.JSON {
			return writeJSON(stdout, map[string]any{
				"remote_path": remotePath,
				"local_path":  dest,
				"bytes":       n,
			})
		}
		fmt.Fprintf(stdout, "Downloaded %s -> %s (%d bytes)\n", remotePath, dest, n)
	}
	return 0
}

func cmdSync(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "preview changes without modifying remote files")
	del := fs.Bool("delete", false, "delete remote files not present locally")
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 2 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli sync <local-dir> <remote-dir> [--dry-run] [--delete]"))
	}
	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	report, err := cli.Sync(ctx, client, cli.SyncOptions{
		LocalDir:  pos[0],
		RemoteDir: pos[1],
		DryRun:    *dryRun,
		Delete:    *del,
	})
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, report)
	}
	prefix := "Sync completed"
	if report.DryRun {
		prefix = "Sync dry-run"
	}
	fmt.Fprintf(stdout, "%s: mkdir=%d upload=%d skip=%d delete=%d\n",
		prefix, report.CreatedDirs, report.Uploaded, report.Skipped, report.Deleted)
	for _, act := range report.Actions {
		fmt.Fprintf(stdout, "  %-6s %s (%s)\n", act.Action, act.RemotePath, act.Reason)
	}
	return 0
}

func cmdDiff(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var ignoreFlags ignoreListFlag
	fs.Var(&ignoreFlags, "ignore", "ignore pattern (repeatable or comma-separated; defaults: .git, .DS_Store, *.tmp)")
	noDefaultIgnore := fs.Bool("no-default-ignore", false, "do not include default ignore patterns (.git, .DS_Store, *.tmp)")
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 2 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli diff <local-dir> <remote-path> [--ignore pattern] [--json]"))
	}
	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	report, err := cli.Diff(ctx, client, cli.DiffOptions{
		LocalDir:        pos[0],
		RemoteDir:       pos[1],
		Ignore:          ignoreFlags,
		NoDefaultIgnore: *noDefaultIgnore,
	})
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, report)
	}
	fmt.Fprintf(stdout, "Diff %s <-> %s: only_local=%d only_remote=%d modified=%d unchanged=%d\n",
		report.LocalDir, report.RemoteDir, report.OnlyLocal, report.OnlyRemote, report.Modified, report.Unchanged)
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "STATUS\tPATH\tLOCAL\tREMOTE\tREASON")
	for _, entry := range report.Entries {
		localSize := "-"
		if entry.Status != cli.DiffStatusOnlyRemote {
			localSize = fmt.Sprintf("%d", entry.LocalSize)
		}
		remoteSize := "-"
		if entry.Status != cli.DiffStatusOnlyLocal {
			remoteSize = fmt.Sprintf("%d", entry.RemoteSize)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", entry.Status, entry.RelPath, localSize, remoteSize, entry.Reason)
	}
	_ = tw.Flush()
	return 0
}

func cmdPull(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "preview changes without modifying local files")
	del := fs.Bool("delete", false, "delete local files not present remotely")
	var ignoreFlags ignoreListFlag
	fs.Var(&ignoreFlags, "ignore", "ignore pattern (repeatable or comma-separated; defaults: .git, .DS_Store, *.tmp)")
	noDefaultIgnore := fs.Bool("no-default-ignore", false, "do not include default ignore patterns (.git, .DS_Store, *.tmp)")
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 2 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli pull <remote-path> <local-dir> [--dry-run] [--delete] [--ignore pattern] [--json]"))
	}
	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	report, err := cli.Pull(ctx, client, cli.PullOptions{
		RemoteDir:       pos[0],
		LocalDir:        pos[1],
		DryRun:          *dryRun,
		Delete:          *del,
		Ignore:          ignoreFlags,
		NoDefaultIgnore: *noDefaultIgnore,
	})
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, report)
	}
	prefix := "Pull completed"
	if report.DryRun {
		prefix = "Pull dry-run"
	}
	fmt.Fprintf(stdout, "%s: mkdir=%d download=%d skip=%d delete=%d bytes=%d\n",
		prefix, report.CreatedDirs, report.Downloaded, report.Skipped, report.Deleted, report.Bytes)
	for _, act := range report.Actions {
		fmt.Fprintf(stdout, "  %-8s %s (%s)\n", act.Action, act.RelPath, act.Reason)
	}
	return 0
}

type ignoreListFlag []string

func (f *ignoreListFlag) String() string {
	return strings.Join(*f, ",")
}

func (f *ignoreListFlag) Set(val string) error {
	*f = append(*f, val)
	return nil
}

func cmdWatch(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intervalStr := fs.String("interval", cli.DefaultWatchInterval.String(), "poll interval (e.g. 2s, 500ms)")
	debounceStr := fs.String("debounce", cli.DefaultWatchDebounce.String(), "change debounce window (e.g. 400ms, 1s)")
	var ignoreFlags ignoreListFlag
	fs.Var(&ignoreFlags, "ignore", "ignore pattern (repeatable or comma-separated; defaults: .git, .DS_Store, *.tmp)")
	noDefaultIgnore := fs.Bool("no-default-ignore", false, "do not include default ignore patterns (.git, .DS_Store, *.tmp)")
	dryRun := fs.Bool("dry-run", false, "preview changes without uploading or creating remote folders")

	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 2 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli watch <local-dir> <remote-dir> [--interval 2s] [--ignore pattern] [--dry-run]"))
	}

	interval, err := time.ParseDuration(strings.TrimSpace(*intervalStr))
	if err != nil || interval <= 0 {
		return fail(stderr, fmt.Errorf("invalid --interval %q: must be a positive Go duration (e.g. 2s, 500ms)", *intervalStr))
	}
	debounce, err := time.ParseDuration(strings.TrimSpace(*debounceStr))
	if err != nil || debounce < 0 {
		return fail(stderr, fmt.Errorf("invalid --debounce %q: must be a valid Go duration (e.g. 400ms)", *debounceStr))
	}

	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}

	watchCtx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	var outMu sync.Mutex
	onEvent := func(ev cli.WatchEvent) {
		outMu.Lock()
		defer outMu.Unlock()
		if gf.JSON {
			raw, _ := json.Marshal(ev)
			fmt.Fprintln(stdout, string(raw))
			return
		}
		ts := ev.Timestamp.Local().Format("15:04:05")
		switch ev.Event {
		case "ready":
			mode := "live"
			if ev.DryRun {
				mode = "dry-run"
			}
			fmt.Fprintf(stdout, "[%s] Watching %s -> %s (%s, interval=%s, debounce=%s)\n",
				ts, ev.LocalPath, ev.RemotePath, mode, interval, debounce)
		case "mkdir":
			fmt.Fprintf(stdout, "[%s] %-6s %s\n", ts, "mkdir", ev.RemotePath)
		case "upload":
			prefix := "upload"
			if ev.DryRun {
				prefix = "dryrun"
			}
			suffix := ""
			if ev.Deduplicated {
				suffix = " [dedup]"
			}
			fmt.Fprintf(stdout, "[%s] %-6s %s (%d bytes, %s)%s\n", ts, prefix, ev.RemotePath, ev.Size, ev.Reason, suffix)
		case "skip":
			fmt.Fprintf(stdout, "[%s] %-6s %s (%s)\n", ts, "skip", ev.RemotePath, ev.Reason)
		case "error":
			fmt.Fprintf(stderr, "[%s] error  %s: %s\n", ts, ev.RemotePath, ev.Error)
		}
	}

	report, err := cli.Watch(watchCtx, client, cli.WatchOptions{
		LocalDir:        pos[0],
		RemoteDir:       pos[1],
		Interval:        interval,
		Debounce:        debounce,
		Ignore:          ignoreFlags,
		NoDefaultIgnore: *noDefaultIgnore,
		DryRun:          *dryRun,
		OnEvent:         onEvent,
	})
	if err != nil {
		return fail(stderr, err)
	}

	outMu.Lock()
	defer outMu.Unlock()
	if gf.JSON {
		raw, _ := json.Marshal(map[string]any{
			"event":  "summary",
			"report": report,
		})
		fmt.Fprintln(stdout, string(raw))
		return 0
	}
	fmt.Fprintf(stdout, "Watch stopped: mkdir=%d upload=%d skip=%d errors=%d\n",
		report.CreatedDirs, report.Uploaded, report.Skipped, report.Errors)
	return 0
}

func cmdShare(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	fs.SetOutput(stderr)
	password := fs.String("password", "", "optional alphanumeric share password")
	expires := fs.String("expires", "", "expiry duration (e.g. 7d, 24h, 30m)")
	mode := fs.String("mode", "default", "delivery mode: default|gallery|reading")
	burn := fs.Bool("burn", false, "enable burn-after-reading")
	downloads := fs.Int("downloads", 0, "optional download allowance")
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 1 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli share <remote-path> [--password ...] [--expires 7d] [--mode default|gallery|reading] [--burn]"))
	}

	expSecs, err := cli.ParseDurationSeconds(*expires)
	if err != nil {
		return fail(stderr, err)
	}
	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	res, err := client.Share(ctx, &cli.ShareRequest{
		Path:             pos[0],
		Password:         *password,
		ExpiresSeconds:   expSecs,
		DeliveryMode:     *mode,
		BurnAfterReading: *burn,
		RemainDownloads:  *downloads,
	})
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintln(stdout, res.URL)
	return 0
}

func cmdSearch(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(stderr)
	extFlag := fs.String("ext", "", "comma-separated file extensions")
	minSize := fs.Int64("min-size", 0, "minimum size in bytes")
	maxSize := fs.Int64("max-size", 0, "maximum size in bytes")
	days := fs.Int("days", 0, "modified within N days")
	page := fs.Int("page", 1, "page number")
	pageSize := fs.Int("page-size", 20, "page size")
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	query := strings.Join(pos, " ")
	var exts []string
	if strings.TrimSpace(*extFlag) != "" {
		for _, part := range strings.Split(*extFlag, ",") {
			if t := strings.TrimSpace(part); t != "" {
				exts = append(exts, t)
			}
		}
	}
	if strings.TrimSpace(query) == "" && len(exts) == 0 && *minSize == 0 && *maxSize == 0 && *days == 0 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli search <query> [--ext md,pdf]"))
	}

	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	res, err := client.Search(ctx, &cli.SearchRequest{
		Query:      query,
		Extensions: exts,
		MinSize:    *minSize,
		MaxSize:    *maxSize,
		Days:       *days,
		Page:       *page,
		PageSize:   *pageSize,
	})
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "Found %d result(s) via %s:\n", res.Total, res.Provider)
	tw := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "SIZE\tPATH\tMATCH\tSNIPPET")
	for _, it := range res.Items {
		snippet := strings.ReplaceAll(strings.TrimSpace(it.SnippetText), "\n", " ")
		if len(snippet) > 80 {
			snippet = snippet[:77] + "..."
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", it.Size, it.VirtualPath, it.MatchIn, snippet)
	}
	_ = tw.Flush()
	return 0
}

func cmdRm(ctx context.Context, args []string, gf globalFlags, stdout, stderr io.Writer, httpClient *http.Client) int {
	fs := flag.NewFlagSet("rm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	permanent := fs.Bool("permanent", false, "permanently delete instead of moving to trash")
	pos, err := parseFlagsFlexible(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) < 1 {
		return fail(stderr, fmt.Errorf("usage: pagenest-cli rm <remote-path> [--permanent]"))
	}
	client, _, err := newClientFromFlags(gf, httpClient)
	if err != nil {
		return fail(stderr, err)
	}
	res, err := client.Rm(ctx, pos[0], *permanent)
	if err != nil {
		return fail(stderr, err)
	}
	if gf.JSON {
		return writeJSON(stdout, res)
	}
	fmt.Fprintf(stdout, "Removed %s\n", res.Path)
	return 0
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `pagenest-cli - Developer CLI for PageNest

Usage:
  pagenest-cli [global flags] <command> [command flags] [args...]

Global flags:
  --url <url>        PageNest server URL (overrides PAGENEST_URL and config)
  --token <token>    Fine-grained PAT (overrides PAGENEST_TOKEN and config)
  --config <path>    Config file path (default ~/.config/pagenest/config.json)
  --json             Output machine-readable JSON

Commands:
  login --url <url> --token <token>    Verify PAT and save credentials (0600)
  whoami                               Show user, token scopes, path boundary, quota
  ls [remote-path]                     List directory entries or file metadata
  mkdir <remote-path>                  Create directory (supports --parents=true)
  upload <local-path> <remote-dir>     Upload file or directory recursively (--overwrite)
  download <remote-path> [local-path]  Download file (use "-" for stdout)
  sync <local-dir> <remote-dir>        Incremental one-way sync (--dry-run, --delete)
  diff <local-dir> <remote-path>       Compare local and remote directories (--ignore, --json)
  pull <remote-path> <local-dir>       Incremental remote-to-local pull (--dry-run, --delete, --ignore)
  watch <local-dir> <remote-dir>       Continuously watch & sync (--interval, --ignore, --dry-run)
  share <remote-path>                  Create share link (--password, --expires, --mode, --burn)
  search <query>                       Full-text search (--ext, --min-size, --max-size, --days)
  rm <remote-path>                     Remove file or directory (--permanent)
  version                              Show CLI version`)
}
