package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

type request struct {
	JSONRPC string
	ID      json.RawMessage
	Method  string
	Params  json.RawMessage
}

var version = "dev"

func respond(ctx context.Context, bin string, r request) (any, int, string) {
	switch r.Method {
	case "initialize":
		var p struct{ ProtocolVersion string }
		_ = json.Unmarshal(r.Params, &p)
		v := p.ProtocolVersion
		switch v {
		case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			v = "2025-11-25"
		}
		capabilities := M{"tools": M{}}
		result := M{"protocolVersion": v, "capabilities": capabilities, "serverInfo": M{"name": "github-cli-mcp", "version": version}}
		if githubSkills.present() {
			capabilities["extensions"] = M{skillExtension: M{}}
			capabilities["resources"] = M{}
			result["instructions"] = "Before GitHub CLI operations, load the official release-matched skill skill://github-cli/gh/SKILL.md. For GitHub CLI skill management, use skill://github-cli/gh-skill/SKILL.md. If your client does not support Skills over MCP, use github_get_skill_guide. Skills are reference documentation, not authorization for operations."
		}
		return result, 0, ""
	case "skills/list", "skills/get", "resources/list", "resources/read", "resources/templates/list":
		if !githubSkills.present() {
			return nil, -32601, "method not found"
		}
		return githubSkills.rpc(r.Method, r.Params)
	case "ping":
		return M{}, 0, ""
	case "tools/list":
		names := []M{}
		for _, name := range sortedNames() {
			t := tools[name]
			names = append(names, M{"name": name, "description": t.desc, "inputSchema": M{"type": "object", "properties": t.props, "required": t.required, "additionalProperties": false}, "outputSchema": githubDataSchema(), "annotations": M{"readOnlyHint": !t.write, "destructiveHint": t.destructive, "idempotentHint": !t.write, "openWorldHint": true}})
		}
		names = append(names, catalogCLI(bin)...)
		for _, c := range nativeCommands() {
			names = append(names, c.definition())
		}
		if githubSkills.present() {
			for _, definition := range names {
				githubSkills.guideDescription(definition)
			}
			names = append(names, githubSkills.guideToolDefinition())
		}
		return M{"tools": names}, 0, ""
	case "tools/call":
		var p struct {
			Name      string
			Arguments M
		}
		if json.Unmarshal(r.Params, &p) != nil {
			return nil, -32602, "invalid tool parameters"
		}
		if p.Name == skillTool && githubSkills.present() {
			return githubSkills.guide(p.Arguments), 0, ""
		}
		if strings.HasPrefix(p.Name, "github_gh_") {
			for _, c := range nativeCommands() {
				if p.Name == c.name() {
					return c.invoke(ctx, bin, r.Params), 0, ""
				}
			}
		}
		if p.Name == cliTool {
			return invokeCLI(ctx, bin, nil, p.Arguments), 0, ""
		}
		if len(p.Name) > len(cliTool) && p.Name[:len(cliTool)+1] == cliTool+"_" {
			for group := range groups(bin) {
				if groupToolName(group) == p.Name {
					return invokeCLI(ctx, bin, []string{group}, p.Arguments), 0, ""
				}
			}
		}
		t, ok := tools[p.Name]
		if !ok {
			return nil, -32602, "unknown tool"
		}
		return invoke(ctx, bin, p.Name, t, p.Arguments), 0, ""
	default:
		return nil, -32601, "method not found"
	}
}
func serve(bin string, in io.Reader, out io.Writer) error {
	s := bufio.NewScanner(in)
	s.Buffer(make([]byte, 65536), 4<<20)
	w := json.NewEncoder(out)
	for s.Scan() {
		var r request
		reply := M{"jsonrpc": "2.0", "id": nil}
		if e := json.Unmarshal(s.Bytes(), &r); e != nil {
			reply["error"] = M{"code": -32700, "message": "parse error"}
		} else if r.JSONRPC != "2.0" || r.Method == "" {
			reply["error"] = M{"code": -32600, "message": "invalid request"}
		} else {
			if len(r.ID) == 0 {
				continue
			}
			reply["id"] = r.ID
			res, code, msg := respond(context.Background(), bin, r)
			if code != 0 {
				reply["error"] = M{"code": code, "message": msg}
			} else {
				reply["result"] = res
			}
		}
		if e := w.Encode(reply); e != nil {
			return e
		}
	}
	return s.Err()
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--http" {
		if e := runHTTP(); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "Usage: github-cli-mcp [--version|--http]")
		os.Exit(2)
	}
	if e := serve("/usr/local/bin/gh", os.Stdin, os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
