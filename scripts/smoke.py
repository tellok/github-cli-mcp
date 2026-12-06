import base64, hashlib, json, socket, subprocess, sys, time, urllib.error, urllib.request
from contextlib import closing

image, version = sys.argv[1:]
d = lambda *a, **k: subprocess.check_output(["docker", *a], **k).decode().strip()
assert d("run", "--rm", "--entrypoint", "/usr/local/bin/gh", image, "--version").startswith(f"gh version {version} ")
init = {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-11-25"}}
listing = {"jsonrpc":"2.0","id":2,"method":"tools/list"}
def call(i, name, args):
    return {"jsonrpc":"2.0","id":i,"method":"tools/call","params":{"name":name,"arguments":{"args":args}}}
raw_version = call(3, "github_cli", ["--version"])
issue_help = call(4, "github_cli_issue", ["--help"])
alias_set = call(5, "github_cli_alias", ["set", "mcp-check", "issue list"])
alias_list = call(6, "github_cli_alias", ["list"])
native_help = {"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"github_gh_pr_view","arguments":{"flags":{"help":True}}}}
bad_type = {"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"github_gh_pr_view","arguments":{"flags":{"web":"not-a-bool"}}}}
def rpc(i, method, params=None):
    return {"jsonrpc": "2.0", "id": i, "method": method, "params": params or {}}
skills_list = rpc(9, "skills/list")
skills_get = rpc(10, "skills/get", {"uri": "skill://github-cli/gh/SKILL.md"})
fallback = rpc(11, "tools/call", {"name": "github_get_skill_guide", "arguments": {"skill": "gh"}})
skills_read = rpc(12, "resources/read", {"uri": "skill://github-cli/gh/SKILL.md"})
lines = "\n".join(map(json.dumps, [init, listing, raw_version, issue_help, alias_set, alias_list, native_help, bad_type,
    skills_list, skills_get, fallback, skills_read])) + "\n"
answers = [json.loads(x) for x in d("run", "--rm", "-i", image, input=lines.encode()).splitlines()]
assert answers[0]["result"]["serverInfo"]["name"] == "github-cli-mcp"
by_name = {t["name"]: t for t in answers[1]["result"]["tools"]}
names = set(by_name)
assert len(names) == len(answers[1]["result"]["tools"]), "duplicate MCP name"
native = {name for name in names if name.startswith("github_gh_")}
assert len(native) > 100
assert {"github_gh_pr_view", "github_gh_release_create", "github_gh_workflow_run", "github_gh_issue_list"} <= native
pr_view = by_name["github_gh_pr_view"]
assert pr_view["inputSchema"]["properties"]["flags"]["properties"]["web"]["type"] == "boolean"
for name in native:
    tool = by_name[name]
    metadata = tool["_meta"]["io.github.tellok/github-cli"]
    fields = metadata.get("json_fields")
    if not fields:
        continue
    props = tool["inputSchema"]["properties"].get("flags", {}).get("properties", {})
    enum = props.get("json", {}).get("items", {}).get("enum")
    if enum is not None:
        assert enum == fields, f"upstream JSON fields do not match the schema enum: {name}"
        assert "Native --json fields not listed" not in tool["description"], name

repo_list = by_name["github_gh_repo_list"]
assert len(repo_list["description"].encode("utf-8")) < 1000, repo_list["description"]
assert "github_get_skill_guide" in repo_list["description"]
assert "Prefer this typed tool" in repo_list["description"]
assert "stargazerCount in flags.json" in repo_list["description"]
assert "github_gh_repo_list" in by_name["github_cli_repo"]["description"]
assert "PREFER a matching typed github_gh_*" in by_name["github_cli"]["description"]
routes = {
    "pr": ("github_gh_pr_list", "github_gh_pr_view", "github_gh_pr_create", "github_gh_pr_edit"),
    "issue": ("github_gh_issue_list", "github_gh_issue_view", "github_gh_issue_create", "github_gh_issue_edit"),
    "release": ("github_release_list", "github_release_get", "github_release_latest", "github_release_create", "github_release_edit", "github_release_asset_upload"),
    "workflow": ("github_workflow_list", "github_workflow_dispatch"),
    "run": ("github_run_list", "github_run_get", "github_run_rerun", "github_run_cancel"),
}
for group, shortcuts in routes.items():
    desc = by_name[f"github_cli_{group}"]["description"]
    assert all(name in by_name and name in desc for name in shortcuts), (group, desc)
    assert "untyped args fallback" in desc and "github_get_skill_guide" in desc, desc
    assert len(desc.encode("utf-8")) <= 1000, (group, len(desc.encode("utf-8")))
repo_fields = repo_list["inputSchema"]["properties"]["flags"]["properties"]["json"]["items"]["enum"]
assert {"name", "stargazerCount", "visibility"} <= set(repo_fields)
print(f'gh repo list: {len(repo_list["description"].encode("utf-8"))} description bytes, {len(repo_fields)} upstream JSON fields')
def output(answer):
    assert not answer["result"]["isError"], answer
    return json.loads(answer["result"]["content"][0]["text"])
assert output(answers[2])["stdout"].startswith(f"gh version {version} ")
assert "gh issue" in output(answers[3])["stdout"]
assert output(answers[4])["exit_code"] == 0
assert "mcp-check" in output(answers[5])["stdout"]
assert "gh pr view" in output(answers[6])["stdout"]
assert answers[6]["result"]["structuredContent"] == output(answers[6])
assert answers[7]["result"]["isError"]
assert {"github_cli_api", "github_cli_pr", "github_cli_repo", "github_cli_secret", "github_cli_release"} <= names
assert {"github_release_create", "github_release_edit", "github_release_delete", "github_release_asset_upload", "github_workflow_dispatch"} <= names
capabilities = answers[0]["result"]["capabilities"]
assert "io.modelcontextprotocol/skills" in capabilities["extensions"] and "resources" in capabilities
entries = {s["frontmatter"]["name"]: s for s in answers[8]["result"]["skills"]}
assert set(entries) == {"gh"}
assert entries["gh"] == answers[9]["result"]["skill"]
assert by_name["github_get_skill_guide"]["description"].startswith("CALL THIS FIRST:"), "missing read-first guide cue"
assert all("github_get_skill_guide" in t["description"] for n, t in by_name.items() if n != "github_get_skill_guide")
assert "/gh/SKILL.md" in by_name["github_gh_skill_search"]["description"]
assert "gh-skill/SKILL.md" not in json.dumps(answers[1])
assert by_name["github_get_skill_guide"]["inputSchema"]["properties"]["skill"]["enum"] == ["gh"]
assert answers[10]["result"]["content"][0]["text"] == answers[11]["result"]["contents"][0]["text"]
for index, resource in enumerate(res for entry in entries.values() for res in entry["resources"]):
    call = rpc(50 + index, "resources/read", {"uri": resource["uri"]})
    payload = (json.dumps(call) + "\n").encode()
    item = json.loads(d("run", "--rm", "-i", image, input=payload))["result"]["contents"][0]
    data = item["text"].encode() if "text" in item else base64.b64decode(item["blob"])
    assert len(data) == resource["size"] and hashlib.sha256(data).hexdigest() == resource["digest"].removeprefix("sha256:")
token = "test-" + "a" * 40
cid = d("run","--rm","-d","-p","127.0.0.1::8080","-e",f"GITHUB_MCP_HTTP_TOKEN={token}",image,"--http")
try:
    addr = d("port", cid, "8080/tcp")
    def req(auth=False, request=listing):
        headers={"Content-Type":"application/json","Accept":"application/json, text/event-stream"}
        if auth: headers["Authorization"]="Bearer "+token
        return urllib.request.urlopen(urllib.request.Request("http://"+addr+"/mcp",data=json.dumps(request).encode(),headers=headers),timeout=4)
    for i in range(30):
        try:
            req()
        except urllib.error.HTTPError as e:
            assert e.code == 401, e.code
            break
        except OSError:
            time.sleep(.25)
    else:
        raise RuntimeError("HTTP listener did not become ready")
    with closing(req(True)) as response:
        assert {t["name"] for t in json.load(response)["result"]["tools"]} == names
    with closing(req(True, skills_list)) as response:
        assert {s["frontmatter"]["name"]: s for s in json.load(response)["result"]["skills"]} == entries
    with closing(req(True, skills_get)) as response:
        assert json.load(response)["result"]["skill"] == entries["gh"]
    with closing(req(True, skills_read)) as response:
        assert json.load(response)["result"] == answers[11]["result"]
    with closing(req(True, fallback)) as response:
        assert json.load(response)["result"] == answers[10]["result"]
    with closing(req(True, raw_version)) as response:
        assert output(json.load(response))["stdout"].startswith(f"gh version {version} ")
finally:
    d("rm", "-f", cid)
print(f"Verified gh {version}, {len(names)} tools over stdio and authenticated Streamable HTTP")
