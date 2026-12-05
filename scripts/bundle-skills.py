"""Bundle official Agent Skills from the same checked-out release as gh metadata."""
import base64
import json
from pathlib import Path
import re
import sys

import yaml

root = Path(sys.argv[1]).resolve(strict=True)
out = []
for directory in sorted(root.iterdir()):
    index = directory / "SKILL.md"
    if not index.is_file():
        continue
    if directory.is_symlink() or index.is_symlink():
        raise ValueError(f"Unexpected link: {directory}")
    first, separator, remainder = index.read_bytes().decode("utf-8").partition("\n")
    if first.strip() != "---" or not separator:
        raise ValueError(f"No frontmatter: {index}")
    lines = remainder.splitlines()
    end = next(i for i, line in enumerate(lines) if line.rstrip() == "---")
    metadata = yaml.safe_load("\n".join(lines[:end]))
    if not isinstance(metadata, dict) or metadata.get("name") != directory.name:
        raise ValueError(f"Skill name does not match its directory: {index}")
    if not re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", directory.name):
        raise ValueError(f"Invalid skill name: {index}")
    if not isinstance(metadata.get("description"), str) or not metadata["description"].strip():
        raise ValueError(f"Missing description: {index}")
    files = {}
    for entry in sorted(directory.rglob("*")):
        if entry.is_symlink():
            raise ValueError(f"Unexpected link: {entry}")
        if entry.is_file():
            data = entry.read_bytes()
            files[entry.relative_to(directory).as_posix()] = base64.b64encode(data).decode("ascii")
        elif not entry.is_dir():
            raise ValueError(f"Unexpected nonordinary file: {entry}")
    out.append({"frontmatter": metadata, "files": files})
if not {"gh", "gh-skill"} <= {s["frontmatter"]["name"] for s in out}:
    raise ValueError("Upstream gh and gh-skill are required; check the release source")
print(json.dumps(out, ensure_ascii=False, allow_nan=False, sort_keys=True, separators=(",", ":")))
