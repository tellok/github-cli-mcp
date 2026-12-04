import json, socket, subprocess, sys, time, urllib.error, urllib.request
from contextlib import closing

image, version = sys.argv[1:]
d = lambda *a, **k: subprocess.check_output(["docker", *a], **k).decode().strip()
assert d("run", "--rm", "--entrypoint", "/usr/local/bin/gh", image, "--version").startswith(f"gh version {version} ")
init = {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-11-25"}}
listing = {"jsonrpc":"2.0","id":2,"method":"tools/list"}
lines = "\n".join(map(json.dumps, [init, listing])) + "\n"
answers = [json.loads(x) for x in d("run", "--rm", "-i", image, input=lines.encode()).splitlines()]
assert answers[0]["result"]["serverInfo"]["name"] == "github-cli-mcp"
names = {t["name"] for t in answers[1]["result"]["tools"]}
assert {"github_release_create", "github_release_edit", "github_release_delete", "github_release_asset_upload", "github_workflow_dispatch"} <= names
token = "test-" + "a" * 40
cid = d("run","--rm","-d","-p","127.0.0.1::8080","-e",f"GITHUB_MCP_HTTP_TOKEN={token}",image,"--http")
try:
    addr = d("port", cid, "8080/tcp")
    def req(auth=False):
        headers={"Content-Type":"application/json","Accept":"application/json, text/event-stream"}
        if auth: headers["Authorization"]="Bearer "+token
        return urllib.request.urlopen(urllib.request.Request("http://"+addr+"/mcp",data=json.dumps(listing).encode(),headers=headers),timeout=4)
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
finally:
    d("rm", "-f", cid)
print(f"Verified gh {version}, {len(names)} tools over stdio and authenticated Streamable HTTP")
