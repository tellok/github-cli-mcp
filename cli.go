package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const cliTool = "github_cli"

const preferTypedTool = "PREFER a matching typed github_gh_* tool with named flags. Use this untyped args fallback only when no matching typed tool is available."

var (
	groupLine                  = regexp.MustCompile(`^  ([a-z][a-z0-9-]*):\s+(.+)$`)
	tokenShape                 = regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}|gh[pousr]_[A-Za-z0-9]{20,}`)
	groupCache                 sync.Map
	workspaceOnce              sync.Once
	workspace, workspaceConfig string
	workspaceError             error
)

func cliDir() (string, string, error) {
	workspaceOnce.Do(func() {
		// The image starts in a dedicated, unprivileged working directory. On a
		// development machine never inherit the host checkout or credential store.
		if wd, _ := os.Getwd(); wd == "/workspace" {
			workspace = wd
		} else {
			workspace, workspaceError = os.MkdirTemp("", "gh-mcp-workspace-")
		}
		if workspaceError == nil {
			workspaceConfig, workspaceError = os.MkdirTemp("", "gh-mcp-home-")
		}
	})
	return workspace, workspaceConfig, workspaceError
}

func cliEnv(home string, withToken bool) []string {
	out := []string{"HOME=" + home, "GH_CONFIG_DIR=" + home, "GH_PROMPT_DISABLED=1",
		"GH_NO_UPDATE_NOTIFIER=1", "GH_NO_EXTENSION_UPDATE_NOTIFIER=1", "NO_COLOR=1",
		"LC_ALL=C", "GIT_TERMINAL_PROMPT=0"}
	for _, key := range []string{"PATH", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "all_proxy", "no_proxy", "GH_HOST", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"} {
		if !withToken && strings.Contains(key, "TOKEN") {
			continue
		}
		if value, ok := os.LookupEnv(key); ok {
			out = append(out, key+"="+value)
		}
	}
	return out
}

func redactCLI(s string) string {
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GITHUB_MCP_HTTP_TOKEN"} {
		if value := os.Getenv(key); value != "" {
			s = strings.ReplaceAll(s, value, "[REDACTED]")
		}
	}
	return tokenShape.ReplaceAllString(s, "[REDACTED]")
}

func groups(bin string) map[string]string {
	if cached, ok := groupCache.Load(bin); ok {
		return cached.(map[string]string)
	}
	out := map[string]string{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--help")
	// A disposable config keeps catalog names independent of installed aliases
	// or extensions; all of those still work through the raw argument tool.
	if home, err := os.MkdirTemp("", "gh-mcp-help-"); err == nil {
		defer os.RemoveAll(home)
		cmd.Dir = home
		cmd.Env = cliEnv(home, false)
		if help, err := cmd.Output(); err == nil {
			section := ""
			for _, line := range strings.Split(string(help), "\n") {
				if line != "" && line[0] != ' ' {
					section = strings.TrimSpace(line)
				}
				if !strings.HasSuffix(section, "COMMANDS") || section == "ALIAS COMMANDS" {
					continue
				}
				if m := groupLine.FindStringSubmatch(line); len(m) == 3 {
					out[m[1]] = strings.TrimSpace(m[2])
				}
			}
		}
	}
	if len(out) > 0 {
		groupCache.Store(bin, out)
	}
	return out
}

func groupToolName(name string) string { return cliTool + "_" + strings.ReplaceAll(name, "-", "_") }
func cliSchema() M {
	return M{"type": "object", "properties": M{
		"args":  M{"type": "array", "items": M{"type": "string"}, "description": "Original gh argv tokens; omit the gh executable. Include --help for the CLI's own syntax."},
		"input": M{"type": "string", "description": "Optional UTF-8 stdin; supports gh flags that read from -."},
		"cwd":   M{"type": "string", "description": "Optional working directory relative to the isolated container workspace."},
	}, "required": []string{"args"}, "additionalProperties": false}
}

type typedRoute struct{ name, purpose string }

var typedRoutes = map[string][]typedRoute{
	"repo":     {{"github_gh_repo_list", "to list repositories or compare stars (use stargazerCount in flags.json)"}, {"github_gh_repo_view", "to view one repository"}},
	"pr":       {{"github_gh_pr_list", "to list pull requests"}, {"github_gh_pr_view", "to view a pull request"}, {"github_gh_pr_create", "to create a pull request"}, {"github_gh_pr_edit", "to edit a pull request"}},
	"issue":    {{"github_gh_issue_list", "to list issues"}, {"github_gh_issue_view", "to view an issue"}, {"github_gh_issue_create", "to create an issue"}, {"github_gh_issue_edit", "to edit an issue"}},
	"release":  {{"github_release_list", "to list releases"}, {"github_release_get", "to view a release by tag"}, {"github_release_latest", "to get the latest release"}, {"github_release_create", "to create a release"}, {"github_release_edit", "to edit a release"}, {"github_release_asset_upload", "to upload a release asset"}},
	"workflow": {{"github_workflow_list", "to list workflows"}, {"github_workflow_dispatch", "to dispatch a workflow"}},
	"run":      {{"github_run_list", "to list runs"}, {"github_run_get", "to view a run"}, {"github_run_rerun", "to rerun a workflow"}, {"github_run_cancel", "to cancel a run"}},
}

func typedGroupPreference(group string, available map[string]bool) string {
	var choices []string
	for _, route := range typedRoutes[group] {
		if available[route.name] {
			choices = append(choices, route.name+" "+route.purpose)
		}
	}
	if len(choices) == 0 {
		return preferTypedTool
	}
	return "PREFER these typed tools when available in this session: " + strings.Join(choices, "; ") + ". Use this untyped args fallback only when no matching typed tool is available."
}

func catalogCLI(bin string) []M {
	annotation := M{"readOnlyHint": false, "destructiveHint": true, "idempotentHint": false, "openWorldHint": true}
	entries := []M{{"name": cliTool, "description": preferTypedTool + " Run any original gh command with its native flags. Use [\"--help\"] or [\"help\",\"reference\"] for discovery. Includes writes when credentials permit; commands are not retried.", "inputSchema": cliSchema(), "outputSchema": cliOutputSchema(), "annotations": annotation}}
	available := map[string]bool{}
	for name := range tools {
		available[name] = true
	}
	for _, command := range nativeCommands() {
		available[command.name()] = true
	}
	names := []string{}
	g := groups(bin)
	for name := range g {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		description := typedGroupPreference(name, available)
		entries = append(entries, M{"name": groupToolName(name), "description": description + " gh " + name + ": " + g[name] + " Pass its subcommand and flags in args.", "inputSchema": cliSchema(), "outputSchema": cliOutputSchema(), "annotations": annotation})
	}
	return entries
}

func invokeCLI(ctx context.Context, bin string, prefix []string, a M) M {
	if len(a) == 0 {
		return toolResult("args must be an array of strings", true)
	}
	for key := range a {
		if key != "args" && key != "input" && key != "cwd" {
			return toolResult("Unsupported argument", true)
		}
	}
	raw, ok := a["args"].([]any)
	if !ok {
		return toolResult("args must be an array of strings", true)
	}
	argv := append([]string{}, prefix...)
	for _, v := range raw {
		s, ok := v.(string)
		if !ok || strings.ContainsRune(s, 0) {
			return toolResult("args must contain strings without NUL bytes", true)
		}
		argv = append(argv, s)
	}
	input := ""
	if v, ok := a["input"]; ok {
		input, ok = v.(string)
		if !ok {
			return toolResult("input must be a string", true)
		}
	}
	root, home, err := cliDir()
	if err != nil {
		return toolResult("Cannot initialize isolated gh workspace", true)
	}
	dir := root
	if v, ok := a["cwd"]; ok {
		s, ok := v.(string)
		if !ok || !filepath.IsLocal(s) {
			return toolResult("cwd must be relative to the isolated workspace", true)
		}
		dir, err = filepath.EvalSymlinks(filepath.Join(root, s))
		resolvedRoot, rootErr := filepath.EvalSymlinks(root)
		if err != nil || rootErr != nil || (dir != resolvedRoot && !strings.HasPrefix(dir, resolvedRoot+string(filepath.Separator))) {
			return toolResult("cwd must exist inside the isolated workspace", true)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, cliEnv(home, true), strings.NewReader(input)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	stdout, stderr := new(bounded), new(bounded)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err = cmd.Run()
	code := 0
	if err != nil {
		code = -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
	}
	data := M{"exit_code": code, "stdout_encoding": "utf-8", "stdout": redactCLI(stdout.String()), "stderr": redactCLI(stderr.String()), "truncated": stdout.overflow || stderr.overflow}
	if !utf8.Valid(stdout.Bytes()) {
		data["stdout_encoding"] = "base64"
		data["stdout"] = base64.StdEncoding.EncodeToString([]byte(redactCLI(stdout.String())))
	}
	if ctx.Err() != nil {
		data["error"] = "Command cancelled or timed out; writes are not retried"
	} else if err != nil && cmd.ProcessState == nil {
		data["error"] = "Unable to start gh"
	}
	b, _ := json.Marshal(data)
	result := toolResult(string(b), err != nil)
	result["structuredContent"] = data
	return result
}
