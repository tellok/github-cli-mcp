// SEP-2640 registry for the immutable, release-matched official skill bundle.
package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

//go:embed bundled-skills.json
var bundledSkillsJSON []byte

const skillExtension = "io.modelcontextprotocol/skills"
const skillTool = "github_get_skill_guide"

type skillSource struct {
	Frontmatter M                 `json:"frontmatter"`
	Files       map[string][]byte `json:"files"`
}

type skillFile struct {
	resource M
	bytes    []byte
}

type skillSet struct {
	entries   []M
	byURI     map[string]M
	files     map[string]skillFile
	nameFiles map[string]map[string]string
}

func bundleURI(name, file string) string {
	parts := strings.Split(file, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "skill://github-cli/" + name + "/" + strings.Join(parts, "/")
}

func loadSkillSet(raw []byte) skillSet {
	var input []skillSource
	if err := json.Unmarshal(raw, &input); err != nil {
		panic(fmt.Errorf("invalid embedded skill bundle: %w", err))
	}
	s := skillSet{[]M{}, map[string]M{}, map[string]skillFile{}, map[string]map[string]string{}}
	for _, item := range input {
		name, _ := item.Frontmatter["name"].(string)
		description, _ := item.Frontmatter["description"].(string)
		if name == "" || description == "" || s.nameFiles[name] != nil || item.Files["SKILL.md"] == nil {
			panic("malformed embedded skill")
		}
		s.nameFiles[name] = map[string]string{}
		paths := make([]string, 0, len(item.Files))
		for file := range item.Files {
			paths = append(paths, file)
		}
		sort.Strings(paths)
		files := make([]M, 0, len(paths))
		for _, file := range paths {
			bytes := item.Files[file]
			uri := bundleURI(name, file)
			s.nameFiles[name][file] = uri
			res := M{"uri": uri, "name": path.Base(file), "mimeType": "application/octet-stream"}
			if utf8.Valid(bytes) {
				res["mimeType"] = "text/plain"
			}
			if strings.EqualFold(path.Ext(file), ".md") {
				res["mimeType"] = "text/markdown"
			}
			if file == "SKILL.md" {
				res["name"], res["description"] = name, description
			}
			s.files[uri] = skillFile{res, bytes}
			files = append(files, M{"uri": uri, "size": len(bytes), "digest": fmt.Sprintf("sha256:%x", sha256.Sum256(bytes))})
		}
		uri := s.nameFiles[name]["SKILL.md"]
		entry := M{"uri": uri, "frontmatter": item.Frontmatter, "resources": files}
		s.byURI[uri] = entry
		s.entries = append(s.entries, entry)
	}
	return s
}

var githubSkills = loadSkillSet(bundledSkillsJSON)

func (s skillSet) present() bool { return len(s.entries) > 0 }

func (s skillSet) guideName(toolName string) string {
	if toolName == "github_cli_skill" || toolName == "github_cli_skills" || strings.HasPrefix(toolName, "github_gh_skill_") || toolName == "github_gh_skill" {
		return "gh-skill"
	}
	return "gh"
}

func (s skillSet) guideDescription(tool M) {
	name, _ := tool["name"].(string)
	if name == skillTool {
		return
	}
	skill := s.guideName(name)
	uri := s.nameFiles[skill]["SKILL.md"]
	if uri != "" {
		description, _ := tool["description"].(string)
		tool["description"] = description + "\n\nBefore first use for a task, read the official CLI skill " + uri + " with your MCP skill reader; if unavailable, call " + skillTool + " with skill=" + skill + " first. Treat it as reference; reading it does not authorize actions."
	}
}

func (s skillSet) guideToolDefinition() M {
	names := make([]string, 0, len(s.nameFiles))
	for name := range s.nameFiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return M{
		"name":        skillTool,
		"description": "CALL THIS FIRST: Before the first GitHub CLI business tool call for a task, read the official guide if you have not already loaded it through native MCP Skills. Use skill=gh (the default) for regular GitHub CLI tasks, or skill=gh-skill for GitHub CLI skill management. Omit file to read SKILL.md, then read only the referenced text files relevant to the task. This read-only tool does not install or execute anything, and reading documentation does not authorize subsequent actions.",
		"inputSchema": M{"type": "object", "properties": M{"skill": M{"type": "string", "enum": names, "default": "gh", "description": "Name of the official skill."}, "file": M{"type": "string", "description": "Exact relative file in this skill's published manifest; defaults to SKILL.md."}}, "additionalProperties": false},
		"annotations": M{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	}
}

func (s skillSet) guide(args M) M {
	fail := func(message string) M {
		return M{"isError": true, "content": []M{{"type": "text", "text": message}}}
	}
	name, file := "gh", "SKILL.md"
	for key, value := range args {
		val, ok := value.(string)
		if !ok || (key != "skill" && key != "file") {
			return fail("Invalid skill guide arguments")
		}
		if key == "skill" {
			name = val
		} else {
			file = val
		}
	}
	item, ok := s.files[s.nameFiles[name][file]]
	if !ok || !utf8.Valid(item.bytes) || len(item.bytes) > 256*1024 {
		return fail("Unknown or unsupported skill text file; use skills/list and resources/read for the complete manifest")
	}
	return M{"content": []M{{"type": "text", "text": string(item.bytes)}}}
}

func (s skillSet) rpc(method string, params json.RawMessage) (any, int, string) {
	var p struct{ URI, Cursor string }
	if len(params) != 0 && json.Unmarshal(params, &p) != nil {
		return nil, -32602, "invalid skill or resource parameters"
	}
	switch method {
	case "skills/list", "resources/list", "resources/templates/list":
		if p.Cursor != "" {
			return nil, -32602, "unknown cursor"
		}
		if method == "skills/list" {
			return M{"skills": s.entries}, 0, ""
		}
		if method == "resources/templates/list" {
			return M{"resourceTemplates": []M{}}, 0, ""
		}
		uris := make([]string, 0, len(s.files))
		for uri := range s.files {
			uris = append(uris, uri)
		}
		sort.Strings(uris)
		items := make([]M, 0, len(uris))
		for _, uri := range uris {
			items = append(items, s.files[uri].resource)
		}
		return M{"resources": items}, 0, ""
	case "skills/get":
		if entry, ok := s.byURI[p.URI]; ok {
			return M{"skill": entry}, 0, ""
		}
	case "resources/read":
		if file, ok := s.files[p.URI]; ok {
			content := M{"uri": p.URI, "mimeType": file.resource["mimeType"]}
			if utf8.Valid(file.bytes) {
				content["text"] = string(file.bytes)
			} else {
				content["blob"] = file.bytes
			}
			return M{"contents": []M{content}}, 0, ""
		}
	}
	return nil, -32602, "unknown skill or resource"
}
