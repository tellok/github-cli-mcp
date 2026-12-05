package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fakeCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "gh")
	s := `#!/bin/sh
case "$1" in
 --help) printf 'CORE COMMANDS\n  issue:  Work with issues\n  pr:  Work with pull requests\n  project:  Projects\nADDITIONAL COMMANDS\n  api:  API\n  ssh-key: Keys\nHELP TOPICS\n  formatting:  Help\n';;
 issue) shift; test "$1" = create || exit 5; shift; printf '<%s>' "$@"; cat;;
 api) printf '%s' "$GH_TOKEN"; printf '%s' "$GH_TOKEN" >&2; exit 7;;
 binary) printf '\377\033emit';;
 *) exit 5;;
esac
`
	if err := os.WriteFile(bin, []byte(s), 0700); err != nil {
		t.Fatal(err)
	}
	return bin
}
func cliResult(t *testing.T, v M) M {
	t.Helper()
	out := M{}
	if err := json.Unmarshal([]byte(v["content"].([]M)[0]["text"].(string)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func TestCLIOriginalArgsAndDiscovery(t *testing.T) {
	bin := fakeCLI(t)
	catalog := catalogCLI(bin)
	names := []string{}
	for _, entry := range catalog {
		names = append(names, entry["name"].(string))
	}
	got := strings.Join(names, ",")
	want := "github_cli,github_cli_api,github_cli_issue,github_cli_pr,github_cli_project,github_cli_ssh_key"
	if got != want {
		t.Fatalf("got %s; want %s", got, want)
	}
	params := json.RawMessage(`{"name":"github_cli_issue","arguments":{"args":["create","--title","keep $HOME; literal","--body-file","-"],"input":"body\n"}}`)
	result, status, _ := respond(context.Background(), bin, request{Method: "tools/call", Params: params})
	if status != 0 || result.(M)["isError"] == true {
		t.Fatalf("unexpected response: %+v", result)
	}
	data := cliResult(t, result.(M))
	if data["stdout"] != "<--title><keep $HOME; literal><--body-file><->body\n" {
		t.Fatalf("argv or stdin was altered: %+v", data)
	}
}
func TestCLIExitCodeAndRedaction(t *testing.T) {
	bin := fakeCLI(t)
	t.Setenv("GH_TOKEN", "arbitrary-test-token")
	got := invokeCLI(context.Background(), bin, nil, M{"args": []any{"api"}})
	data := cliResult(t, got)
	if got["isError"] != true || data["exit_code"] != float64(7) || data["stdout"] != "[REDACTED]" || data["stderr"] != "[REDACTED]" {
		t.Fatalf("exit or redaction mismatch: %+v", data)
	}
	data = cliResult(t, invokeCLI(context.Background(), bin, nil, M{"args": []any{"binary"}}))
	if data["stdout_encoding"] != "base64" || data["stdout"] != "/xtlbWl0" {
		t.Fatalf("binary lost: %+v", data)
	}
}
func TestCLIRejectInvalidCwdAndArgs(t *testing.T) {
	for _, a := range []M{
		{"args": []any{"api"}, "cwd": "../outside"},
		{"args": []any{"api"}, "cwd": "/etc"},
		{"args": []any{"a\x00b"}},
		{"args": []any{1}},
	} {
		if v := invokeCLI(context.Background(), "/not-installed", nil, a); v["isError"] != true {
			t.Fatalf("accepted %+v", a)
		}
	}
}

func TestNativeGHHeadless(t *testing.T) {
	bin, err := exec.LookPath("gh")
	if err != nil {
		t.Skip("gh not installed in this test environment")
	}
	var names = map[string]bool{}
	for _, tool := range catalogCLI(bin) {
		names[tool["name"].(string)] = true
	}
	for _, name := range []string{"github_cli_issue", "github_cli_pr", "github_cli_api", "github_cli_secret", "github_cli_release"} {
		if !names[name] {
			t.Fatalf("native command not discoverable: %s", name)
		}
	}
	for _, c := range []struct {
		args   []any
		expect string
	}{
		{[]any{"--version"}, "gh version"},
		{[]any{"release", "create", "--help"}, "gh release create"},
		{[]any{"alias", "set", "mcp-check", "issue list"}, ""},
		{[]any{"alias", "list"}, "mcp-check"},
	} {
		result := invokeCLI(context.Background(), bin, nil, M{"args": c.args})
		if result["isError"] == true {
			t.Fatalf("native call failed: %+v", result)
		}
		v := cliResult(t, result)
		if !strings.Contains(v["stdout"].(string), c.expect) {
			t.Fatalf("wrong native response: %+v", v)
		}
	}
}

func TestTypedGroupPreferenceUsesOnlyDiscoverableTools(t *testing.T) {
	got := typedGroupPreference("pr", map[string]bool{"github_gh_pr_list": true, "github_gh_issue_create": true})
	if !strings.Contains(got, "github_gh_pr_list to list pull requests") ||
		strings.Contains(got, "github_gh_pr_create") || strings.Contains(got, "github_gh_issue_create") ||
		!strings.Contains(got, "untyped args fallback") {
		t.Fatalf("wrong PR routing: %q", got)
	}
	if got := typedGroupPreference("pr", nil); got != preferTypedTool {
		t.Fatalf("missing generic fallback for a runtime without a typed catalog: %q", got)
	}
}
