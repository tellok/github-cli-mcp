package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSkillBundle(t *testing.T) {
	fixture := []skillSource{
		{M{"name": "gh", "description": "official", "metadata": M{"upstream": "release"}}, map[string][]byte{"SKILL.md": []byte("official\n"), "references/link file.md": []byte("reference\n"), "assets/raw": {0xff}}},
	}
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	save := githubSkills
	githubSkills = loadSkillSet(data)
	t.Cleanup(func() { githubSkills = save })
	call := func(method, params string) M {
		t.Helper()
		result, code, msg := respond(context.Background(), "/does-not-exist", request{Method: method, Params: json.RawMessage(params)})
		if code != 0 {
			t.Fatalf("%s: %s (%d)", method, msg, code)
		}
		return result.(M)
	}
	init := call("initialize", `{"protocolVersion":"2025-11-25"}`)
	caps := init["capabilities"].(M)
	if caps["resources"] == nil || caps["extensions"].(M)[skillExtension] == nil {
		t.Fatal(caps)
	}
	entries := call("skills/list", "{}")["skills"].([]M)
	if len(entries) != 1 || entries[0]["frontmatter"].(M)["metadata"].(M)["upstream"] != "release" {
		t.Fatal(entries)
	}
	uri := "skill://github-cli/gh/SKILL.md"
	if entry := call("skills/get", fmt.Sprintf(`{"uri":%q}`, uri))["skill"].(M); entry["uri"] != uri {
		t.Fatal(entry)
	}
	for _, entry := range entries[0]["resources"].([]M) {
		file := call("resources/read", fmt.Sprintf(`{"uri":%q}`, entry["uri"]))["contents"].([]M)[0]
		var bytes []byte
		if text, ok := file["text"].(string); ok {
			bytes = []byte(text)
		} else {
			bytes = file["blob"].([]byte)
		}
		if entry["size"] != len(bytes) || entry["digest"] != fmt.Sprintf("sha256:%x", sha256.Sum256(bytes)) {
			t.Fatal(entry)
		}
	}
	if _, code, _ := respond(context.Background(), "/does-not-exist", request{Method: "resources/read", Params: json.RawMessage(`{"uri":"skill://github-cli/gh/../../etc/passwd"}`)}); code != -32602 {
		t.Fatal(code)
	}
	for _, tool := range call("tools/list", "{}")["tools"].([]M) {
		desc, _ := tool["description"].(string)
		if tool["name"] != skillTool && !strings.Contains(desc, "call "+skillTool) {
			t.Fatal(tool["name"])
		}
	}
	definition := M{"name": "github_gh_skill_search", "description": "Original upstream first line."}
	githubSkills.guideDescription(definition)
	if desc := definition["description"].(string); !strings.HasPrefix(desc, "Original upstream first line.") || !strings.Contains(desc, "/gh/SKILL.md") {
		t.Fatal(desc)
	}
	if result := call("tools/call", `{"name":"github_get_skill_guide","arguments":{"skill":"gh-skill"}}`); result["isError"] != true {
		t.Fatal(result)
	}
	if _, code, _ := respond(context.Background(), "/does-not-exist", request{Method: "resources/read", Params: json.RawMessage(`{"uri":"skill://github-cli/gh-skill/SKILL.md"}`)}); code != -32602 {
		t.Fatal(code)
	}
	fallback := call("tools/call", `{"name":"github_get_skill_guide","arguments":{"file":"references/link file.md"}}`)
	if fallback["content"].([]M)[0]["text"] != "reference\n" {
		t.Fatal(fallback)
	}
	if result := call("tools/call", `{"name":"github_get_skill_guide","arguments":{"file":"../../etc/passwd"}}`); result["isError"] != true {
		t.Fatal(result)
	}
}
