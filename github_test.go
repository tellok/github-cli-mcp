package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseWrites(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-gh")
	script := `#!/bin/sh
case "$*" in
  *"GET "*"releases/tags/v1.2.3") printf '{"id":42}';;
  *"POST "*"repos/demo/project/releases") test "$(cat)" = '{"body":"a note","draft":true,"name":"New release","tag_name":"v1.2.3"}' || exit 1; printf '{"id":42}';;
  *"PATCH "*"repos/demo/project/releases/42") test "$(cat)" = '{"body":"","make_latest":"legacy"}' || exit 1; printf '{"id":42}';;
  *"DELETE "*"repos/demo/project/releases/42") exit 0;;
  *"POST "*"repos/demo/project/actions/workflows/build.yml/dispatches") test "$(cat)" = '{"inputs":{"smoke":"true"},"ref":"main"}' || exit 1; exit 0;;
  *"release upload "*" v1.2.3 "*) for last do :; done; test "$(cat "$last")" = hello; exit $?;;
  *) exit 1;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		tool string
		a    M
	}{
		{"github_release_create", M{"title": "New release", "body": "a note", "draft": true}},
		{"github_release_edit", M{"body": "", "make_latest": "legacy"}},
		{"github_release_delete", M{}},
		{"github_release_asset_upload", M{"content_base64": "aGVsbG8=", "filename": "notes.txt"}},
		{"github_workflow_dispatch", M{"workflow": "build.yml", "ref": "main", "inputs": M{"smoke": "true"}}},
	} {
		c.a["owner"] = "demo"
		c.a["repo"] = "project"
		if strings.Contains(c.tool, "release") {
			c.a["tag"] = "v1.2.3"
		}
		if got := invoke(context.Background(), bin, c.tool, tools[c.tool], c.a); got["isError"] == true {
			t.Fatalf("%s: %+v", c.tool, got)
		}
	}
}
func TestReleaseToolReturnsUpstreamDiagnostic(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-gh")
	message := "gh: Resource not accessible by integration (HTTP 403)\ngh: Check the Actions permission."
	script := "#!/bin/sh\nprintf '%s\\n' '" + message + "' >&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	value, code, issue := respond(context.Background(), bin, request{
		Method: "tools/call",
		Params: json.RawMessage(`{"name":"github_release_get","arguments":{"owner":"demo","repo":"project","tag":"v1"}}`),
	})
	if code != 0 {
		t.Fatalf("unexpected JSON-RPC error %d: %s", code, issue)
	}
	result := value.(M)
	if result["isError"] != true || result["content"].([]M)[0]["text"] != message {
		t.Fatalf("upstream diagnostic changed: %+v", result)
	}
}

func TestRejectUnsafeIdentifiers(t *testing.T) {
	for _, x := range []M{
		{"owner": "demo", "repo": "../../other", "tag": "v1"},
		{"owner": "demo", "repo": "test", "tag": "--help"},
		{"owner": "demo", "repo": "test", "tag": "v1/../x"},
		{"owner": "demo", "repo": "test", "tag": "v1", "raw_argv": []any{"--hostname"}},
	} {
		if got := invoke(context.Background(), "/not-installed", "github_release_delete", tools["github_release_delete"], x); got["isError"] != true {
			t.Fatalf("accepted %+v", x)
		}
	}
}
func TestHTTPDiscovery(t *testing.T) {
	token := strings.Repeat("t", 32)
	m, err := newHTTP("/unused", token, "")
	if err != nil {
		t.Fatal(err)
	}
	expected := len(tools) + 1
	if githubSkills.present() {
		expected++ // The artifact also bundles the read-only skill guide.
	}
	for _, authed := range []bool{false, true} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		r.Header.Set("Content-Type", "application/json")
		if authed {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		m.ServeHTTP(w, r)
		if !authed {
			if w.Code != http.StatusUnauthorized {
				t.Fatal(w.Code)
			}
			continue
		}
		var v struct{ Result struct{ Tools []M } }
		if json.NewDecoder(w.Body).Decode(&v) != nil || w.Code != http.StatusOK || len(v.Result.Tools) != expected {
			t.Fatalf("bad discovery: %+v", v)
		}
	}
}
