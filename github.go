package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type M = map[string]any
type tool struct {
	desc               string
	props              M
	required           []string
	write, destructive bool
}

var shortRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
var tagRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/+~-]{0,254}$`)
var fields = M{
	"owner":                  str("GitHub user or organization, not a hostname.", 100),
	"repo":                   str("Repository name only.", 100),
	"tag":                    str("Release Git tag.", 255),
	"title":                  str("Release title.", 256),
	"body":                   str("Release notes Markdown. Use an empty string to clear.", 125000),
	"target_commitish":       str("Branch or commit SHA for creation of a missing tag.", 255),
	"draft":                  boolean("Save as a draft."),
	"prerelease":             boolean("Mark as prerelease."),
	"generate_release_notes": boolean("Ask GitHub to generate release notes."),
	"make_latest":            M{"type": "string", "maxLength": 16, "enum": []string{"true", "false", "legacy"}, "description": "Mark this release as latest, or use GitHub's legacy ordering."},
	"limit":                  M{"type": "integer", "minimum": 1, "maximum": 100, "description": "Results on one page (default 30)."},
	"page":                   M{"type": "integer", "minimum": 1, "maximum": 100, "description": "Page number (default 1)."},
	"filename":               str("Release asset basename, letters/numbers/dot/underscore/hyphen only.", 180),
	"content_base64":         str("Base64 content, up to 2 MiB decoded; supply data, not a host path.", 2796204),
	"overwrite":              boolean("Replace a same-named asset. GitHub CLI deletes the old asset before uploading the replacement."),
	"asset_id":               M{"type": "integer", "minimum": 1, "maximum": 9007199254740991, "description": "Numeric release asset ID."},
	"workflow":               str("Workflow numeric ID or YAML filename (not a path).", 180),
	"ref":                    str("Branch or tag to dispatch the workflow on.", 255),
	"run_id":                 M{"type": "integer", "minimum": 1, "maximum": 9007199254740991, "description": "Numeric Actions run ID."},
	"inputs":                 M{"type": "object", "additionalProperties": M{"type": "string"}, "maxProperties": 20, "description": "Workflow dispatch input names and string values."},
}

func str(d string, n int) M { return M{"type": "string", "description": d, "maxLength": n} }
func boolean(d string) M    { return M{"type": "boolean", "description": d} }
func spec(d string, req, opt string, w, destructive bool) tool {
	needed := append([]string{"owner", "repo"}, strings.Fields(req)...)
	p := M{}
	for _, k := range append(append([]string{}, needed...), strings.Fields(opt)...) {
		p[k] = fields[k]
	}
	return tool{d, p, needed, w, destructive}
}

var tools = map[string]tool{
	"github_release_list":         spec("List releases in a GitHub repository.", "", "limit page", false, false),
	"github_release_get":          spec("Read a release and its attachment metadata by tag.", "tag", "", false, false),
	"github_release_latest":       spec("Read the latest published non-prerelease.", "", "", false, false),
	"github_release_create":       spec("Create a release. GitHub can also create the tag at the specified commit or branch if it does not exist.", "tag", "title body target_commitish draft prerelease generate_release_notes make_latest", true, false),
	"github_release_edit":         spec("Edit release metadata by tag; fields omitted are unchanged.", "tag", "title body draft prerelease make_latest", true, true),
	"github_release_delete":       spec("Delete the release and its assets, but leave the Git tag intact.", "tag", "", true, true),
	"github_release_asset_upload": spec("Upload data as a release asset. With overwrite, GitHub CLI deletes the previous asset before uploading; a failed upload can leave the old asset missing.", "tag filename content_base64", "overwrite", true, true),
	"github_release_asset_delete": spec("Permanently delete a release asset by its numeric ID.", "asset_id", "", true, true),
	"github_workflow_list":        spec("List Actions workflows.", "", "limit page", false, false),
	"github_workflow_dispatch":    spec("Dispatch an existing workflow on a branch or tag. The workflow may consume minutes and perform any of its configured actions.", "workflow ref", "inputs", true, true),
	"github_run_list":             spec("List recent Actions runs.", "", "limit page", false, false),
	"github_run_get":              spec("Read an Actions run by ID.", "run_id", "", false, false),
	"github_run_rerun":            spec("Re-run an Actions workflow run; its jobs can have side effects.", "run_id", "", true, true),
	"github_run_cancel":           spec("Cancel an Actions workflow run.", "run_id", "", true, true),
}

func sortedNames() []string {
	out := make([]string, 0, len(tools))
	for k := range tools {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The native gh api command forwards GitHub JSON without claiming a fixed
// payload schema. Keep the original text for older MCP clients.
func githubDataSchema() M {
	return M{"type": "object", "properties": M{"data": M{"description": "Original GitHub JSON returned by gh api; structure depends on the endpoint."}}, "required": []string{"data"}, "additionalProperties": false}
}

func toolResult(s string, e bool) M {
	return M{"content": []M{{"type": "text", "text": s}}, "isError": e}
}
func validate(t tool, a M) error {
	for _, k := range t.required {
		if _, ok := a[k]; !ok {
			return fmt.Errorf("missing field: %s", k)
		}
	}
	for k, v := range a {
		pv, ok := t.props[k]
		if !ok {
			return fmt.Errorf("unknown field: %s", k)
		}
		p := pv.(M)
		valid := false
		switch p["type"] {
		case "string":
			s, ok := v.(string)
			if ok {
				valid = len(s) <= p["maxLength"].(int) && !strings.ContainsRune(s, 0)
				if k != "body" && k != "title" {
					valid = valid && s != ""
				}
			}
			if enum, ok := p["enum"].([]string); ok {
				valid = false
				for _, x := range enum {
					if s == x {
						valid = true
					}
				}
			}
		case "boolean":
			_, valid = v.(bool)
		case "integer":
			n, ok := v.(float64)
			max := float64(100)
			if k == "asset_id" || k == "run_id" {
				max = 9007199254740991
			}
			valid = ok && n >= 1 && n <= max && n == float64(int64(n))
		case "object":
			m, ok := v.(map[string]any)
			valid = ok && len(m) <= 20
			for x, y := range m {
				s, ok := y.(string)
				valid = valid && ok && len(x) <= 100 && shortRE.MatchString(x) && len(s) <= 4096 && !strings.ContainsRune(s, 0)
			}
		}
		if !valid {
			return fmt.Errorf("invalid field: %s", k)
		}
	}
	for _, k := range []string{"owner", "repo", "filename", "workflow"} {
		if v, ok := a[k].(string); ok && (!shortRE.MatchString(v) || strings.HasPrefix(v, "-") || v == "." || v == "..") {
			return fmt.Errorf("invalid identifier: %s", k)
		}
	}
	for _, k := range []string{"tag", "ref", "target_commitish"} {
		if v, ok := a[k].(string); ok {
			if !tagRE.MatchString(v) || strings.Contains(v, "..") || strings.Contains(v, "//") || strings.HasSuffix(v, "/") {
				return fmt.Errorf("invalid ref: %s", k)
			}
		}
	}
	return nil
}

type bounded struct {
	bytes.Buffer
	overflow bool
}

func (b *bounded) Write(p []byte) (int, error) {
	n := len(p)
	left := (2 << 20) - b.Len()
	if n > left {
		p = p[:left]
		b.overflow = true
	}
	_, e := b.Buffer.Write(p)
	return n, e
}

var httpCode = regexp.MustCompile(`(?i)(?:HTTP[ /]+|status[ :]+)([45][0-9]{2})`)

func run(ctx context.Context, bin, dir string, argv []string, input []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = dir
	for _, k := range []string{"PATH", "GH_TOKEN", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GH_CONFIG_DIR="+dir, "HOME="+dir, "NO_COLOR=1", "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = bytes.NewReader(input)
	out, errOut := new(bounded), new(bounded)
	cmd.Stdout = out
	cmd.Stderr = errOut
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("GitHub CLI timed out; writes are not retried")
	}
	if out.overflow {
		return nil, fmt.Errorf("GitHub response exceeds 2 MiB; use a smaller page")
	}
	if err != nil {
		if !errOut.overflow {
			if diagnostic := strings.TrimRight(errOut.String(), "\r\n"); strings.TrimSpace(diagnostic) != "" {
				return nil, errors.New(redactCLI(diagnostic))
			}
		}
		if m := httpCode.FindSubmatch(errOut.Bytes()); len(m) == 2 {
			return nil, fmt.Errorf("GitHub HTTP %s; check permissions, repository, and arguments", m[1])
		}
		return nil, fmt.Errorf("GitHub CLI failed; verify GH_TOKEN, permissions, and arguments")
	}
	b := bytes.TrimSpace(out.Bytes())
	if len(b) == 0 {
		return []byte(`{"ok":true}`), nil
	}
	if !json.Valid(b) {
		return []byte(`{"ok":true}`), nil
	}
	return b, nil
}
func api(ctx context.Context, bin, dir, method, endpoint string, payload M) ([]byte, error) {
	argv := []string{"api", "--hostname", "github.com", "--method", method, "--header", "Accept: application/vnd.github+json"}
	var input []byte
	if payload != nil {
		argv = append(argv, "--input", "-")
		input, _ = json.Marshal(payload)
	}
	return run(ctx, bin, dir, append(argv, "--", endpoint), input)
}
func invoke(ctx context.Context, bin, name string, t tool, a M) M {
	if err := validate(t, a); err != nil {
		return toolResult(err.Error(), true)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "github-cli-mcp-")
	if err != nil {
		return toolResult("Cannot create temporary work directory", true)
	}
	defer os.RemoveAll(dir)
	root := "repos/" + a["owner"].(string) + "/" + a["repo"].(string)
	release := root + "/releases"
	txt := func(k string) string { s, _ := a[k].(string); return s }
	num := func(k string) string { return strconv.FormatFloat(a[k].(float64), 'f', 0, 64) }
	page := func() string {
		v := url.Values{}
		for _, k := range []string{"limit", "page"} {
			if _, ok := a[k]; ok {
				key := k
				if key == "limit" {
					key = "per_page"
				}
				v.Set(key, num(k))
			}
		}
		if len(v) == 0 {
			return ""
		}
		return "?" + v.Encode()
	}
	method, path := "GET", ""
	var payload M
	var b []byte
	tagPath := release + "/tags/" + url.PathEscape(txt("tag"))
	copyKeys := func(keys ...string) M {
		v := M{}
		for _, k := range keys {
			if x, ok := a[k]; ok {
				v[k] = x
			}
		}
		if x, ok := v["title"]; ok {
			v["name"] = x
			delete(v, "title")
		}
		return v
	}
	switch name {
	case "github_release_list":
		path = release + page()
	case "github_release_latest":
		path = release + "/latest"
	case "github_release_get":
		path = tagPath
	case "github_release_create":
		method, path = "POST", release
		payload = copyKeys("title", "body", "target_commitish", "draft", "prerelease", "generate_release_notes", "make_latest")
		payload["tag_name"] = txt("tag")
	case "github_release_edit", "github_release_delete":
		if name == "github_release_edit" {
			payload = copyKeys("title", "body", "draft", "prerelease", "make_latest")
			if len(payload) == 0 {
				return toolResult("Provide at least one field to edit", true)
			}
		}
		b, err = api(ctx, bin, dir, "GET", tagPath, nil)
		if err == nil {
			var v struct {
				ID int64 `json:"id"`
			}
			if json.Unmarshal(b, &v) != nil || v.ID < 1 {
				return toolResult("Could not resolve release ID", true)
			}
			path = release + "/" + strconv.FormatInt(v.ID, 10)
			method = "PATCH"
			if name == "github_release_delete" {
				method = "DELETE"
			}
		}
	case "github_release_asset_upload":
		raw, e := base64.StdEncoding.Strict().DecodeString(txt("content_base64"))
		if e != nil || len(raw) == 0 || len(raw) > 2<<20 {
			return toolResult("Asset must be valid base64 and between 1 byte and 2 MiB", true)
		}
		asset := filepath.Join(dir, txt("filename"))
		if os.WriteFile(asset, raw, 0600) != nil {
			return toolResult("Cannot stage asset", true)
		}
		argv := []string{"release", "upload", "--repo", "github.com/" + a["owner"].(string) + "/" + a["repo"].(string)}
		if a["overwrite"] == true {
			argv = append(argv, "--clobber")
		}
		b, err = run(ctx, bin, dir, append(argv, "--", txt("tag"), asset), nil)
	case "github_release_asset_delete":
		method, path = "DELETE", release+"/assets/"+num("asset_id")
	case "github_workflow_list":
		path = root + "/actions/workflows" + page()
	case "github_workflow_dispatch":
		method, path = "POST", root+"/actions/workflows/"+url.PathEscape(txt("workflow"))+"/dispatches"
		payload = copyKeys("ref", "inputs")
	case "github_run_list":
		path = root + "/actions/runs" + page()
	case "github_run_get":
		path = root + "/actions/runs/" + num("run_id")
	case "github_run_rerun", "github_run_cancel":
		method = "POST"
		suffix := "rerun"
		if name == "github_run_cancel" {
			suffix = "cancel"
		}
		path = root + "/actions/runs/" + num("run_id") + "/" + suffix
	default:
		return toolResult("Unknown tool", true)
	}
	if err == nil && path != "" {
		b, err = api(ctx, bin, dir, method, path, payload)
	}
	if err != nil {
		return toolResult(err.Error(), true)
	}
	res := toolResult(string(b), false)
	res["structuredContent"] = M{"data": json.RawMessage(b)}
	return res
}

var _ io.Writer = (*bounded)(nil)
