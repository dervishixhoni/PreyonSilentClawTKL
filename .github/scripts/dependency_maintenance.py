#!/usr/bin/env python3
"""
Periodic dependency & security maintenance for a Go module.

Scans with govulncheck (Go vulnerability database, standard library included),
discovers Go module, Go toolchain, gotk4 (tracked at its default branch, since
its tags lag behind), GitHub Actions and container image updates, verifies
them with `scripts/check.sh` (core + GTK), and ships every passing update in a
single `chore/dependency-updates` PR. The PR is merged once the build workflow
passes on it, and when the update changes what is shipped (modules or
toolchain) the next patch tag is pushed, which publishes the release. Updates
that fail verification and vulnerabilities that cannot be fixed by an update
are tracked in labeled issues, closed again once resolved. An incomplete scan
is reported as needing attention instead of as a clean result.
"""

from __future__ import annotations

import argparse
import dataclasses
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Iterable

# Project-specific settings
PROJECT_NAME = "PreyonSilentClawTKL"
CI_WORKFLOW_FILE = "build.yml"
CI_WORKFLOW_NAME = "build"
# Modules that follow their repository's default branch (in lockstep) instead of tags.
BRANCH_TRACKED = {
    "github.com/diamondburned/gotk4/pkg": "diamondburned/gotk4",
    "github.com/diamondburned/gotk4-adwaita/pkg": "diamondburned/gotk4-adwaita",
}
# Verification commands: core packages and CLI, then the GTK app (needs cgo + GTK headers).
CHECK_STEPS = [
    ("Core checks (`scripts/check.sh`)", ["scripts/check.sh"]),
    ("GTK checks (`scripts/check.sh gtk`)", ["scripts/check.sh", "gtk"]),
]
# Kinds that change the shipped binaries; only these produce a release.
RELEASE_KINDS = {"go-module", "go-branch", "go-toolchain"}
BOT_NAME = "dervishixhoni"
BOT_EMAIL = "139445849+dervishixhoni@users.noreply.github.com"

UPDATE_BRANCH = "chore/dependency-updates"
SECURITY_ISSUE_MARKER = f"<!-- {PROJECT_NAME.lower()}-security-scan -->"
HELD_ISSUE_MARKER = f"<!-- {PROJECT_NAME.lower()}-held-updates -->"
USER_AGENT = f"{PROJECT_NAME}-Maintainer/1.0"
MAX_ISOLATIONS = 25

PRERELEASE_RE = re.compile(r"-(?:alpha|beta|rc|pre|dev)", re.IGNORECASE)
# `uses: owner/repo[/path]@v4` or SHA-pinned `uses: owner/repo[/path]@<40-hex> # v4.2.2`
ACTION_USES_RE = re.compile(
    r'^(\s*(?:-\s*)?uses:\s*)([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)((?:/[A-Za-z0-9_./-]+)?)'
    r'@([0-9a-f]{40}|v?\d+(?:\.\d+)*)(\s*#\s*(v?\d+(?:\.\d+)*))?(\s*(?:#.*)?)$'
)
# `container: image:tag@sha256:<digest>` (Docker Hub official images)
CONTAINER_RE = re.compile(
    r'^(\s*(?:-\s*)?(?:container|image):\s*)([a-z0-9._-]+):([A-Za-z0-9._-]+)@(sha256:[0-9a-f]{64})(\s*(?:#.*)?)$'
)
SHA_RE = re.compile(r"^[0-9a-f]{40}$")


@dataclasses.dataclass
class UpdateCandidate:
    key: str
    kind: str  # "go-module", "go-branch", "go-toolchain", "github-action" or "container"
    display_name: str
    current_version: str
    new_version: str
    bump_type: str  # "patch", "minor", "major"
    is_security: bool = False
    advisories: list[dict] = dataclasses.field(default_factory=list)
    target_files: list[str] = dataclasses.field(default_factory=list)
    # go-module / go-branch: module path -> version to `go get`
    modules: dict[str, str] = dataclasses.field(default_factory=dict)
    # Smallest version that fixes every advisory; tried when `new_version` fails verification.
    fixed_version: str | None = None
    # Commit SHA for `new_version` when the action is SHA-pinned in workflow files.
    new_sha: str | None = None
    # container: image name, new tag and digest
    image: str = ""
    new_tag: str = ""
    new_digest: str = ""


@dataclasses.dataclass
class BuildTestResult:
    passed: bool
    failed_step: str = ""
    error_excerpt: str = ""


@dataclasses.dataclass
class HeldUpdate:
    candidate: UpdateCandidate
    reason: str
    details: str = ""


# --- versions ----------------------------------------------------------------

def is_prerelease(version: str) -> bool:
    return bool(PRERELEASE_RE.search(version))


def parse_semver_nums(version: str) -> tuple[int, ...]:
    """Numeric release parts of v1.2.3, 1.2.3, go1.27.5 or a pseudo-version's base."""
    v = version.strip()
    v = v[2:] if v.startswith("go") else v.lstrip("vV")
    nums = []
    for part in re.split(r"[.]", re.split(r"[-+]", v, maxsplit=1)[0]):
        if not part.isdigit():
            break
        nums.append(int(part))
    return tuple(nums or [0])


def version_gt(candidate: str, current: str) -> bool:
    a, b = parse_semver_nums(candidate), parse_semver_nums(current)
    n = max(len(a), len(b))
    return a + (0,) * (n - len(a)) > b + (0,) * (n - len(b))


def classify_bump(current: str, candidate: str) -> str:
    a, b = parse_semver_nums(current), parse_semver_nums(candidate)
    a, b = a + (0, 0, 0), b + (0, 0, 0)
    if b[0] != a[0]:
        return "major"
    if b[1] != a[1]:
        return "minor"
    return "patch"


# --- commands and HTTP ---------------------------------------------------------

def run_cmd(cmd: list[str], check: bool = True, env: dict[str, str] | None = None) -> subprocess.CompletedProcess[str]:
    return subprocess.run(cmd, text=True, capture_output=True, check=check, env={**os.environ, **env} if env else None)


def http_get_text(url: str, headers: dict[str, str] | None = None, timeout: int = 15) -> str | None:
    req = urllib.request.Request(url, headers={"User-Agent": USER_AGENT, **(headers or {})})
    for attempt in range(3):
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                return resp.read().decode("utf-8")
        except urllib.error.HTTPError as e:
            if e.code in (404, 410):
                return None
        except (urllib.error.URLError, TimeoutError, OSError):
            pass
        time.sleep(2 * (attempt + 1))
    return None


def github_headers(token: str | None) -> dict[str, str]:
    headers = {"Accept": "application/vnd.github+json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    return headers


def extract_error_excerpt(output: str, max_lines: int = 45) -> str:
    lines = [ln for ln in output.splitlines() if ln.strip()]
    return "\n".join(lines[-max_lines:])


def iter_json_stream(text: str) -> Iterable[dict]:
    """Objects of a concatenated JSON stream (`go list -json`, `govulncheck -format json`)."""
    dec = json.JSONDecoder()
    i = 0
    while i < len(text):
        while i < len(text) and text[i].isspace():
            i += 1
        if i >= len(text):
            break
        obj, i = dec.raw_decode(text, i)
        yield obj


# --- Go modules and toolchain -----------------------------------------------------

def go_mod_info() -> dict:
    return json.loads(run_cmd(["go", "mod", "edit", "-json"], check=True).stdout)


def go_module_info(path: str, query: str) -> dict | None:
    proc = run_cmd(["go", "list", "-m", "-json", f"{path}@{query}"], check=False)
    if proc.returncode != 0:
        return None
    try:
        return json.loads(proc.stdout)
    except json.JSONDecodeError:
        return None


def scan_go_modules() -> tuple[list[UpdateCandidate], bool]:
    """Tagged updates for the modules required in go.mod (branch-tracked ones excluded)."""
    required = {r["Path"] for r in go_mod_info().get("Require") or []}
    proc = run_cmd(["go", "list", "-m", "-u", "-json", "all"], check=False)
    if proc.returncode != 0:
        return [], False
    candidates = []
    for m in iter_json_stream(proc.stdout):
        path, update = m.get("Path"), m.get("Update")
        if m.get("Main") or path not in required or path in BRANCH_TRACKED or not update:
            continue
        new = update.get("Version", "")
        if not new or is_prerelease(new):
            continue
        candidates.append(
            UpdateCandidate(
                key=path,
                kind="go-module",
                display_name=path,
                current_version=m["Version"],
                new_version=new,
                bump_type=classify_bump(m["Version"], new),
                target_files=["go.mod", "go.sum"],
                modules={path: new},
            )
        )
    return candidates, True


def newest_module_version(path: str, repo: str, github_token: str | None) -> dict | None:
    """The newer of the repository's default-branch HEAD and its latest tag, as `go list -m` info."""
    options = []
    txt = http_get_text(f"https://api.github.com/repos/{repo}/commits/HEAD", headers=github_headers(github_token))
    if txt:
        try:
            sha = json.loads(txt).get("sha", "")
        except json.JSONDecodeError:
            sha = ""
        if SHA_RE.match(sha):
            info = go_module_info(path, sha)
            if info:
                options.append(info)
    latest = go_module_info(path, "latest")
    if latest:
        options.append(latest)
    return max(options, key=lambda i: i.get("Time", "")) if options else None


def scan_branch_tracked(github_token: str | None) -> tuple[UpdateCandidate | None, bool]:
    """One lockstep candidate for every branch-tracked module, never moving one backwards."""
    required = {r["Path"]: r["Version"] for r in go_mod_info().get("Require") or []}
    modules: dict[str, str] = {}
    current: dict[str, str] = {}
    complete = True
    for path, repo in BRANCH_TRACKED.items():
        if path not in required:
            continue
        have = go_module_info(path, required[path])
        newest = newest_module_version(path, repo, github_token)
        if not have or not newest:
            complete = False
            continue
        if newest.get("Time", "") > have.get("Time", "") and newest["Version"] != required[path]:
            modules[path] = newest["Version"]
            current[path] = required[path]
    if not modules:
        return None, complete
    short = lambda p: p.split("/")[2]  # noqa: E731
    return (
        UpdateCandidate(
            key="go-branch",
            kind="go-branch",
            display_name=" + ".join(short(p) for p in modules),
            current_version=", ".join(current[p] for p in modules),
            new_version=", ".join(modules[p] for p in modules),
            bump_type="branch",
            target_files=["go.mod", "go.sum"],
            modules=modules,
        ),
        complete,
    )


def latest_stable_go() -> str | None:
    txt = http_get_text("https://go.dev/dl/?mode=json")
    if not txt:
        return None
    try:
        releases = json.loads(txt)
    except json.JSONDecodeError:
        return None
    stable = [r["version"] for r in releases if r.get("stable")]
    return max(stable, key=parse_semver_nums) if stable else None


def scan_toolchain() -> tuple[UpdateCandidate | None, bool]:
    info = go_mod_info()
    current = info.get("Toolchain") or f"go{info.get('Go', '0')}"
    latest = latest_stable_go()
    if not latest:
        return None, False
    if not version_gt(latest, current):
        return None, True
    return (
        UpdateCandidate(
            key="go-toolchain",
            kind="go-toolchain",
            display_name="Go toolchain",
            current_version=current,
            new_version=latest,
            bump_type=classify_bump(current, latest),
            target_files=["go.mod"],
        ),
        True,
    )


def parse_govulncheck(output: str) -> tuple[dict[str, list[dict]], dict[str, dict]]:
    """Findings from `govulncheck -format json` as module -> [{id, fixed, version}], plus the OSV entries."""
    osvs: dict[str, dict] = {}
    by_module: dict[str, list[dict]] = {}
    for obj in iter_json_stream(output):
        if "osv" in obj:
            osvs[obj["osv"]["id"]] = obj["osv"]
        elif "finding" in obj:
            f = obj["finding"]
            trace = f.get("trace") or [{}]
            module = trace[0].get("module", "")
            entry = {"id": f["osv"], "fixed": f.get("fixed_version", ""), "version": trace[0].get("version", "")}
            if module and entry not in by_module.setdefault(module, []):
                by_module[module].append(entry)
    return by_module, osvs


def advisory(entry: dict, osvs: dict[str, dict]) -> dict:
    o = osvs.get(entry["id"], {})
    cves = [a for a in o.get("aliases") or [] if a.startswith("CVE-")]
    return {"id": entry["id"], "cves": cves, "fixed": entry["fixed"], "url": f"https://pkg.go.dev/vuln/{entry['id']}"}


def run_govulncheck() -> tuple[dict[str, list[dict]], dict[str, dict], bool]:
    """Package-level scan of every package (the GTK ones included): a vulnerable module that is imported counts."""
    proc = run_cmd(["govulncheck", "-format", "json", "-scan", "package", "./..."], check=False)
    if proc.returncode != 0:
        print(proc.stderr, file=sys.stderr)
        return {}, {}, False
    by_module, osvs = parse_govulncheck(proc.stdout)
    return by_module, osvs, True


def apply_go_updates(updates: list[UpdateCandidate]) -> bool:
    gets = [f"{p}@{v}" for u in updates if u.kind in ("go-module", "go-branch") for p, v in u.modules.items()]
    toolchain = next((u for u in updates if u.kind == "go-toolchain"), None)
    if not gets and not toolchain:
        return False
    if toolchain:
        run_cmd(["go", "mod", "edit", f"-toolchain={toolchain.new_version}"], check=True)
    if gets:
        run_cmd(["go", "get", *gets], check=True)
    run_cmd(["go", "mod", "tidy"], check=True)
    return True


# --- GitHub Actions --------------------------------------------------------------------

def resolve_action_sha(repo: str, tag: str, headers: dict[str, str]) -> str | None:
    txt = http_get_text(f"https://api.github.com/repos/{repo}/commits/{tag}", headers=headers)
    if not txt:
        return None
    try:
        sha = json.loads(txt).get("sha")
    except json.JSONDecodeError:
        return None
    return sha if sha and SHA_RE.match(sha) else None


def scan_github_actions(workflow_dir: Path, github_token: str | None) -> list[UpdateCandidate]:
    """Updates for SHA-pinned actions (`@<sha> # vX.Y.Z`)."""
    if not workflow_dir.exists():
        return []
    headers = github_headers(github_token)
    refs: dict[tuple[str, str], list[str]] = {}
    for wf in sorted(workflow_dir.glob("*.y*ml")):
        for line in wf.read_text(encoding="utf-8").splitlines():
            m = ACTION_USES_RE.match(line)
            if m and SHA_RE.match(m.group(4)) and m.group(6):
                files = refs.setdefault((m.group(2), m.group(6)), [])
                if str(wf) not in files:
                    files.append(str(wf))

    latest_cache: dict[str, str | None] = {}
    candidates: list[UpdateCandidate] = []
    for (repo, current), files in sorted(refs.items()):
        if repo not in latest_cache:
            latest_tag = None
            rel = http_get_text(f"https://api.github.com/repos/{repo}/releases/latest", headers=headers)
            if rel:
                try:
                    latest_tag = json.loads(rel).get("tag_name")
                except json.JSONDecodeError:
                    pass
            latest_cache[repo] = latest_tag
        latest = latest_cache[repo]
        if not latest or not re.match(r"^v?\d+(?:\.\d+)*$", latest) or not version_gt(latest, current):
            continue
        new_sha = resolve_action_sha(repo, latest, headers)
        if not new_sha:
            continue
        candidates.append(
            UpdateCandidate(
                key=f"action-{repo.replace('/', '-')}-{current}",
                kind="github-action",
                display_name=repo,
                current_version=current,
                new_version=latest,
                bump_type=classify_bump(current, latest),
                target_files=files,
                new_sha=new_sha,
            )
        )
    return candidates


def apply_action_updates(updates: list[UpdateCandidate]) -> bool:
    action_updates = {(u.display_name, u.current_version): u for u in updates if u.kind == "github-action"}
    if not action_updates:
        return False
    changed = False
    for file_str in sorted({f for u in action_updates.values() for f in u.target_files}):
        path = Path(file_str)
        lines = path.read_text(encoding="utf-8").splitlines(keepends=True)
        out = []
        for line in lines:
            newline = "\n" if line.endswith("\n") else ""
            m = ACTION_USES_RE.match(line.rstrip("\r\n"))
            update = action_updates.get((m.group(2), m.group(6))) if m and SHA_RE.match(m.group(4)) else None
            if update:
                out.append(f"{m.group(1)}{m.group(2)}{m.group(3)}@{update.new_sha} # {update.new_version}{m.group(7)}{newline}")
                changed = True
            else:
                out.append(line)
        path.write_text("".join(out), encoding="utf-8")
    return changed


# --- container images -----------------------------------------------------------------

def tag_shape(tag: str) -> str:
    """Tags of the same series share a shape: '45' -> '#', 'base-20261206.0.635019' -> 'base-#.#.#'."""
    return re.sub(r"\d+", "#", tag)


def choose_container_tag(current_tag: str, tags: dict[str, str]) -> str | None:
    """
    The newest tag in the series of `current_tag`. A plain number (a distribution release, e.g.
    Fedora's 45) only moves to the number that `latest` points at, so a development release
    (rawhide's 46) is never picked.
    """
    shape = tag_shape(current_tag)
    same = [t for t in tags if tag_shape(t) == shape]
    if shape == "#":
        latest_digest = tags.get("latest")
        same = [t for t in same if tags[t] == latest_digest]
    if not same:
        return None
    return max(same, key=lambda t: tuple(int(n) for n in re.findall(r"\d+", t)))


def docker_hub_tags(image: str) -> dict[str, str] | None:
    tags: dict[str, str] = {}
    url = f"https://hub.docker.com/v2/repositories/library/{image}/tags?page_size=100&ordering=last_updated"
    for _ in range(3):  # the newest few hundred tags are plenty
        txt = http_get_text(url)
        if not txt:
            return tags or None
        try:
            page = json.loads(txt)
        except json.JSONDecodeError:
            return tags or None
        for t in page.get("results") or []:
            if t.get("name") and t.get("digest"):
                tags[t["name"]] = t["digest"]
        url = page.get("next")
        if not url:
            break
    return tags


def scan_containers(workflow_dir: Path) -> tuple[list[UpdateCandidate], bool]:
    refs: dict[tuple[str, str, str], list[str]] = {}
    for wf in sorted(workflow_dir.glob("*.y*ml")):
        for line in wf.read_text(encoding="utf-8").splitlines():
            m = CONTAINER_RE.match(line)
            if m:
                files = refs.setdefault((m.group(2), m.group(3), m.group(4)), [])
                if str(wf) not in files:
                    files.append(str(wf))
    candidates = []
    complete = True
    tag_cache: dict[str, dict[str, str] | None] = {}
    for (image, tag, digest), files in sorted(refs.items()):
        if image not in tag_cache:
            tag_cache[image] = docker_hub_tags(image)
        tags = tag_cache[image]
        if not tags:
            complete = False
            continue
        new_tag = choose_container_tag(tag, tags)
        if not new_tag or (new_tag == tag and tags[new_tag] == digest):
            continue
        candidates.append(
            UpdateCandidate(
                key=f"container-{image}-{tag}",
                kind="container",
                display_name=image,
                current_version=f"{tag}@{digest[7:19]}",
                new_version=f"{new_tag}@{tags[new_tag][7:19]}",
                bump_type="image",
                target_files=files,
                image=image,
                new_tag=new_tag,
                new_digest=tags[new_tag],
            )
        )
    return candidates, complete


def apply_container_updates(updates: list[UpdateCandidate]) -> bool:
    by_image = {u.image: u for u in updates if u.kind == "container"}
    if not by_image:
        return False
    changed = False
    for file_str in sorted({f for u in by_image.values() for f in u.target_files}):
        path = Path(file_str)
        out = []
        for line in path.read_text(encoding="utf-8").splitlines(keepends=True):
            newline = "\n" if line.endswith("\n") else ""
            m = CONTAINER_RE.match(line.rstrip("\r\n"))
            u = by_image.get(m.group(2)) if m else None
            if u:
                out.append(f"{m.group(1)}{u.image}:{u.new_tag}@{u.new_digest}{m.group(5)}{newline}")
                changed = True
            else:
                out.append(line)
        path.write_text("".join(out), encoding="utf-8")
    return changed


# --- verification -------------------------------------------------------------------------

def run_build_and_tests() -> BuildTestResult:
    for step_name, cmd in CHECK_STEPS:
        proc = run_cmd(cmd, check=False)
        if proc.returncode != 0:
            return BuildTestResult(False, step_name, extract_error_excerpt((proc.stdout or "") + "\n" + (proc.stderr or "")))
    return BuildTestResult(passed=True)


def apply_updates_clean(updates: list[UpdateCandidate]) -> BuildTestResult | None:
    """Applies the updates; returns a failed result if `go get` itself fails (e.g. incompatible versions)."""
    try:
        apply_go_updates(updates)
    except subprocess.CalledProcessError as e:
        return BuildTestResult(False, "`go get` / `go mod tidy`", extract_error_excerpt((e.stdout or "") + "\n" + (e.stderr or "")))
    apply_action_updates(updates)
    apply_container_updates(updates)
    return None


def apply_and_check(updates: list[UpdateCandidate]) -> BuildTestResult:
    return apply_updates_clean(updates) or run_build_and_tests()


def reset_working_tree() -> None:
    run_cmd(["git", "reset", "--hard", "HEAD"], check=True)
    run_cmd(["git", "clean", "-fd"], check=True)


def verify_on(branch: str, base_branch: str, updates: list[UpdateCandidate]) -> BuildTestResult:
    run_cmd(["git", "checkout", "-B", branch, base_branch], check=True)
    res = apply_and_check(updates)
    reset_working_tree()
    run_cmd(["git", "checkout", base_branch], check=True)
    return res


def select_passing_updates(
    updates: list[UpdateCandidate], base_branch: str
) -> tuple[list[UpdateCandidate], list[HeldUpdate], bool]:
    """Verifies all updates together; on failure isolates them so one bad update doesn't block the rest."""
    if verify_on(UPDATE_BRANCH, base_branch, updates).passed:
        return updates, [], True
    passing: list[UpdateCandidate] = []
    held: list[HeldUpdate] = []
    for idx, candidate in enumerate(updates):
        if idx >= MAX_ISOLATIONS:
            held.append(HeldUpdate(candidate, "Not verified this run (isolation limit reached); retried next run"))
            continue
        res = verify_on("chore/tmp-isolate", base_branch, [candidate])
        if res.passed:
            passing.append(candidate)
            continue
        # A security update that fails at the latest version may still work at the first fixed release.
        if candidate.kind == "go-module" and candidate.fixed_version and candidate.fixed_version != candidate.new_version:
            fallback = dataclasses.replace(
                candidate,
                new_version=candidate.fixed_version,
                bump_type=classify_bump(candidate.current_version, candidate.fixed_version),
                modules={candidate.key: candidate.fixed_version},
            )
            if verify_on("chore/tmp-isolate", base_branch, [fallback]).passed:
                passing.append(fallback)
                continue
        held.append(HeldUpdate(candidate, f"Failed {res.failed_step}", res.error_excerpt))
    return passing, held, False


# --- GitHub: PRs, CI, issues, release ---------------------------------------------------------

def ensure_label(name: str, color: str, description: str) -> None:
    run_cmd(["gh", "label", "create", name, "--color", color, "--description", description, "--force"], check=False)


def get_open_pr_number(branch: str) -> int | None:
    proc = run_cmd(["gh", "pr", "list", "--head", branch, "--state", "open", "--json", "number"], check=False)
    try:
        items = json.loads(proc.stdout) if proc.returncode == 0 and proc.stdout.strip() else []
        return items[0]["number"] if items else None
    except (json.JSONDecodeError, IndexError, KeyError):
        return None


def token_env(token: str | None) -> dict[str, str] | None:
    return {"GH_TOKEN": token, "GITHUB_TOKEN": token} if token else None


def upsert_pr(branch: str, base_branch: str, title: str, body: str, labels: list[str], token: str | None) -> int | None:
    """Pushes `branch` and opens (or updates) its PR; a new PR is opened with `token` when given."""
    run_cmd(["git", "push", "--force", "origin", branch], check=True)
    pr_num = get_open_pr_number(branch)
    if pr_num is None:
        cmd = ["gh", "pr", "create", "--base", base_branch, "--head", branch, "--title", title, "--body", body]
        for lbl in labels:
            cmd.extend(["--label", lbl])
        proc = run_cmd(cmd, check=True, env=token_env(token))
        m = re.search(r"/pull/(\d+)", proc.stdout)
        return int(m.group(1)) if m else get_open_pr_number(branch)
    cmd = ["gh", "pr", "edit", str(pr_num), "--title", title, "--body", body]
    for lbl in labels:
        cmd.extend(["--add-label", lbl])
    run_cmd(cmd, check=False)
    return pr_num


def wait_for_ci(branch: str, head_sha: str, event: str, timeout_s: int = 150 * 60, poll_s: int = 30) -> tuple[bool, str]:
    """
    Waits for the build workflow's `event` run on `head_sha` (a PR's `pull_request` run, or
    `push` for the merged commit on main), dispatching it first for `workflow_dispatch` (used
    when the PR was opened with GITHUB_TOKEN, whose pull_request runs are not started).
    """
    if event == "workflow_dispatch":
        dispatch = run_cmd(["gh", "workflow", "run", CI_WORKFLOW_FILE, "--ref", branch], check=False)
        if dispatch.returncode != 0:
            return False, f"could not dispatch `{CI_WORKFLOW_FILE}`: {dispatch.stderr.strip()}"
    deadline = time.monotonic() + timeout_s
    run_id = None
    while time.monotonic() < deadline:
        proc = run_cmd(
            ["gh", "run", "list", "--workflow", CI_WORKFLOW_FILE, "--branch", branch, "--event", event,
             "--limit", "10", "--json", "databaseId,headSha,status,conclusion,url"],
            check=False,
        )
        try:
            runs = json.loads(proc.stdout) if proc.returncode == 0 and proc.stdout.strip() else []
        except json.JSONDecodeError:
            runs = []
        for r in runs:
            if r.get("headSha") != head_sha:
                continue
            if run_id is None or r.get("databaseId") == run_id:
                run_id = r.get("databaseId")
                if r.get("status") == "completed":
                    return r.get("conclusion") == "success", r.get("url", "")
                break
        time.sleep(poll_s)
    return False, f"timed out waiting for `{CI_WORKFLOW_FILE}` on {head_sha[:7]}"


def wait_for_cache_warming(timeout_s: int = 60 * 60, poll_s: int = 30) -> None:
    """
    Waits for this run's WARM_JOBS (space-separated job names). They compile the `--plan` update
    and save the CI caches for it under main, so the update PR's checks restore them instead of
    compiling from scratch. Their result does not matter: CI checks the PR either way.
    """
    names = set(os.environ.get("WARM_JOBS", "").split())
    run_id = os.environ.get("GITHUB_RUN_ID")
    repo = os.environ.get("GITHUB_REPOSITORY")
    if not names or not run_id or not repo:
        return
    deadline = time.monotonic() + timeout_s
    while time.monotonic() < deadline:
        proc = run_cmd(
            ["gh", "api", f"repos/{repo}/actions/runs/{run_id}/jobs", "--jq", '.jobs[] | [.name, .status] | @tsv'],
            check=False,
        )
        done = {line.split("\t")[0] for line in proc.stdout.splitlines() if line.endswith("\tcompleted")}
        if proc.returncode == 0 and names <= done:
            return
        time.sleep(poll_s)


def merge_pr(pr_num: int, branch: str, base_branch: str, checked_sha: str) -> tuple[bool, str]:
    """
    Merges by fast-forwarding `base_branch` to `checked_sha`, the commit CI passed on (GitHub then
    marks the PR merged), so main gets the update commit exactly as committed with the bot
    identity. Never merges through GitHub: any GitHub-made merge is authored with the token
    owner's profile name. Fails if `base_branch` moved or `branch` no longer points at `checked_sha`.
    """
    run_cmd(["git", "fetch", "origin", base_branch, branch], check=False)
    remote_head = run_cmd(["git", "rev-parse", f"origin/{branch}"], check=False).stdout.strip()
    if remote_head != checked_sha:
        return False, f"`{branch}` is at {remote_head[:7] or 'nothing'}, not the CI-checked {checked_sha[:7]}"
    if run_cmd(["git", "merge-base", "--is-ancestor", f"origin/{base_branch}", checked_sha], check=False).returncode != 0:
        return False, f"`{base_branch}` has new commits; the update branch must be rebased"
    # a plain push is refused unless it fast-forwards, so a concurrent change to main is never lost
    proc = run_cmd(["git", "push", "origin", f"{checked_sha}:refs/heads/{base_branch}"], check=False)
    if proc.returncode != 0:
        return False, proc.stderr.strip()
    # delete the branch only once GitHub has marked the PR merged, or it would show as closed
    for _ in range(30):
        state = run_cmd(["gh", "pr", "view", str(pr_num), "--json", "state", "-q", ".state"], check=False).stdout.strip()
        if state == "MERGED":
            run_cmd(["git", "push", "origin", "--delete", branch], check=False)
            break
        time.sleep(5)
    return True, ""


def compute_next_patch_tag(tags: Iterable[str]) -> str:
    """Highest x.y.z tag (optional leading 'v') with z + 1; 'v1.0.0' if there is none."""
    parsed = []
    for raw in tags:
        m = re.match(r"^(v?)(\d+)\.(\d+)\.(\d+)$", raw.strip())
        if m:
            parsed.append((int(m.group(2)), int(m.group(3)), int(m.group(4)), m.group(1)))
    if not parsed:
        return "v1.0.0"
    major, minor, patch, prefix = max(parsed, key=lambda p: p[:3])
    return f"{prefix}{major}.{minor}.{patch + 1}"


def release(merge_sha: str, has_token: bool) -> tuple[str, str]:
    """
    Tags the merge commit with the next patch version. A tag pushed with MAINTENANCE_TOKEN
    starts the build workflow's release jobs; one pushed with GITHUB_TOKEN does not, so the
    workflow is then dispatched on the tag (allowed for GITHUB_TOKEN).
    Returns (tag, error).
    """
    run_cmd(["git", "fetch", "--tags", "--force", "origin"], check=False)
    tags = run_cmd(["git", "tag", "--list"], check=False).stdout.splitlines()
    tag = compute_next_patch_tag(tags)
    run_cmd(["git", "fetch", "origin", merge_sha], check=False)
    # lightweight tag: it has no tagger, so no identity but the commit's own is recorded
    proc = run_cmd(["git", "tag", tag, merge_sha], check=False)
    if proc.returncode != 0:
        return tag, proc.stderr.strip()
    proc = run_cmd(["git", "push", "origin", f"refs/tags/{tag}"], check=False)
    if proc.returncode != 0:
        return tag, proc.stderr.strip()
    if not has_token:
        proc = run_cmd(["gh", "workflow", "run", CI_WORKFLOW_FILE, "--ref", tag], check=False)
        if proc.returncode != 0:
            return tag, f"tag pushed, but `{CI_WORKFLOW_FILE}` could not be dispatched: {proc.stderr.strip()}"
    return tag, ""


def upsert_tracking_issue(marker: str, title: str, body: str | None, labels: list[str]) -> bool:
    """
    Keeps one open issue (identified by `marker` in its body) in sync with `body`; a `None`
    body closes it. Returns False if GitHub could not be queried.
    """
    proc = run_cmd(
        ["gh", "issue", "list", "--state", "open", "--label", labels[0], "--limit", "100", "--json", "number,body"],
        check=False,
    )
    if proc.returncode != 0:
        return False
    try:
        issues = json.loads(proc.stdout or "[]")
    except json.JSONDecodeError:
        return False
    existing = next((i["number"] for i in issues if marker in (i.get("body") or "")), None)
    if body is None:
        if existing is not None:
            run_cmd(["gh", "issue", "close", str(existing), "--comment", "Resolved by the latest dependency scan."], check=False)
        return True
    full_body = f"{marker}\n{body}"
    if existing is None:
        cmd = ["gh", "issue", "create", "--title", title, "--body", full_body]
        for lbl in labels:
            cmd.extend(["--label", lbl])
    else:
        cmd = ["gh", "issue", "edit", str(existing), "--title", title, "--body", full_body]
    return run_cmd(cmd, check=False).returncode == 0


def format_advisories(advisories: list[dict]) -> str:
    return ", ".join(f"[{a['cves'][0] if a.get('cves') else a['id']}]({a['url']})" for a in advisories)


def format_candidate_table(candidates: list[UpdateCandidate]) -> str:
    rows = ["| Dependency | Type | Current | Proposed | Bump | Security |", "| --- | --- | --- | --- | --- | --- |"]
    for c in candidates:
        sec = ", ".join(a["cves"][0] if a.get("cves") else a["id"] for a in c.advisories) if c.is_security else "No"
        rows.append(f"| `{c.display_name}` | {c.kind} | `{c.current_version}` | `{c.new_version}` | {c.bump_type} | {sec} |")
    return "\n".join(rows)


def write_github_outputs(values: dict[str, str]) -> None:
    out_path = os.environ.get("GITHUB_OUTPUT")
    if out_path:
        with open(out_path, "a", encoding="utf-8") as fh:
            for k, v in values.items():
                fh.write(f"{k}={v}\n")


def write_summary(text: str) -> None:
    print(text)
    summary_file = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary_file:
        Path(summary_file).write_text(text, encoding="utf-8")


# --- main ---------------------------------------------------------------------------------------

def attach_vulnerabilities(
    candidates: list[UpdateCandidate],
    vulns: dict[str, list[dict]],
    osvs: dict[str, dict],
    toolchain: str,
) -> list[tuple[str, str, list[dict], str]]:
    """
    Marks candidates that fix a finding as security updates (adding one at the fixed version
    when no newer tag was found) and returns the findings no update fixes.
    """
    unfixed = []
    by_module = {p: c for c in candidates for p in c.modules}
    for module, entries in sorted(vulns.items()):
        advs = [advisory(e, osvs) for e in entries]
        fixed = max((e["fixed"] for e in entries if e["fixed"]), key=parse_semver_nums, default="")
        if module == "stdlib":
            c = next((c for c in candidates if c.kind == "go-toolchain"), None)
            if c and fixed and not version_gt(fixed.lstrip("v"), c.new_version[2:]):
                c.is_security, c.advisories = True, advs
            else:
                unfixed.append((f"Go standard library ({toolchain})", entries[0]["version"], advs, "no Go release fixes it yet"))
            continue
        c = by_module.get(module)
        if c and fixed and not version_gt(fixed, c.modules[module]):
            c.is_security, c.advisories, c.fixed_version = True, advs, fixed
        elif fixed and c is None:
            candidates.append(
                UpdateCandidate(
                    key=module, kind="go-module", display_name=module, current_version=entries[0]["version"],
                    new_version=fixed, bump_type=classify_bump(entries[0]["version"], fixed), is_security=True,
                    advisories=advs, target_files=["go.mod", "go.sum"], modules={module: fixed}, fixed_version=fixed,
                )
            )
        else:
            unfixed.append((module, entries[0]["version"], advs, "no fixed version available"))
    return unfixed


def main() -> int:
    parser = argparse.ArgumentParser(description=f"{PROJECT_NAME} periodic dependency & security check")
    parser.add_argument("--dry-run", action="store_true", help="Scan and report only without opening PRs")
    parser.add_argument(
        "--plan", action="store_true",
        help="Apply every Go module and toolchain update to the working tree, unverified and uncommitted, and exit",
    )
    parser.add_argument("--workflows-dir", default=".github/workflows", help="Path to workflows directory")
    args = parser.parse_args()

    attention: list[str] = []
    gh_token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    # Opens the PR, so its CI runs on pull_request (GITHUB_TOKEN events start no workflows).
    # The checkout's credentials, also this token when set, push the merge and the release tag.
    maintenance_token = os.environ.get("MAINTENANCE_TOKEN") or None
    has_maintenance_token = bool(maintenance_token)
    toolchain = go_mod_info().get("Toolchain") or "go"

    if args.plan:
        # The update this run will most likely ship (it is usually verified in full), applied so
        # the warm-up jobs can build their CI caches for it while this run verifies it.
        candidates, _ = scan_go_modules()
        branch_candidate, _ = scan_branch_tracked(gh_token)
        tc_candidate, _ = scan_toolchain()
        candidates += [c for c in (branch_candidate, tc_candidate) if c]
        if apply_updates_clean(candidates) is not None:
            reset_working_tree()
        return 0

    # 1. Vulnerabilities
    vulns, osvs, vuln_complete = run_govulncheck()
    if not vuln_complete:
        attention.append("govulncheck failed; the vulnerability scan is incomplete.")

    # 2. Available updates
    candidates, mods_complete = scan_go_modules()
    if not mods_complete:
        attention.append("`go list -m -u all` failed; Go module updates were not checked.")
    branch_candidate, branch_complete = scan_branch_tracked(gh_token)
    if branch_candidate:
        candidates.append(branch_candidate)
    if not branch_complete:
        attention.append("Could not resolve the default-branch version of every branch-tracked module.")
    tc_candidate, tc_complete = scan_toolchain()
    if tc_candidate:
        candidates.append(tc_candidate)
    if not tc_complete:
        attention.append("Could not read the latest Go release from go.dev.")
    unfixed = attach_vulnerabilities(candidates, vulns, osvs, toolchain)

    workflow_dir = Path(args.workflows_dir)
    ci_candidates = scan_github_actions(workflow_dir, gh_token)
    container_candidates, containers_complete = scan_containers(workflow_dir)
    ci_candidates += container_candidates
    if not containers_complete:
        attention.append("Could not read container image tags from Docker Hub.")

    held: list[HeldUpdate] = []
    # GITHUB_TOKEN can't push changes under .github/workflows; that needs MAINTENANCE_TOKEN.
    if has_maintenance_token:
        candidates.extend(ci_candidates)
    else:
        held.extend(HeldUpdate(c, "Workflow files can only be updated with a `MAINTENANCE_TOKEN` secret") for c in ci_candidates)

    report_lines = [f"## {PROJECT_NAME} Dependency & Security Scan\n"]
    report_lines.append(format_candidate_table(candidates) if candidates else "Everything is up to date.")
    security_lines = [f"- `{name}` `{ver}` ({why}) — {format_advisories(advs)}" for name, ver, advs, why in unfixed]
    if security_lines:
        report_lines.append("\n### Vulnerabilities Not Fixed By This Run")
        report_lines.extend(security_lines)

    if args.dry_run:
        if held:
            report_lines.append("\n### Held Back")
            report_lines.extend(f"- `{h.candidate.display_name}`: {h.reason}" for h in held)
        if attention:
            report_lines.append("\n### Needs Attention")
            report_lines.extend(f"- {a}" for a in attention)
        write_summary("\n".join(report_lines) + "\n")
        write_github_outputs({"attention": "true" if attention else "false"})
        return 0

    run_cmd(["git", "config", "user.name", BOT_NAME], check=True)
    run_cmd(["git", "config", "user.email", BOT_EMAIL], check=True)
    base_branch = run_cmd(["git", "rev-parse", "--abbrev-ref", "HEAD"], check=True).stdout.strip() or "main"

    ensure_label("dependencies", "0E8A16", "Dependency updates")
    ensure_label("automated", "1D76DB", "Automated maintenance PR")
    ensure_label("security", "B60205", "Security vulnerability fix")
    ensure_label("action-needed", "D93F0B", "Automated update failed or requires manual action")

    notes: list[str] = []
    passing, failed, together = select_passing_updates(candidates, base_branch) if candidates else ([], [], True)
    held.extend(failed)
    for h in failed:
        if h.candidate.is_security:
            security_lines.append(
                f"- `{h.candidate.display_name}` `{h.candidate.current_version}` (security update failed verification) — "
                f"{format_advisories(h.candidate.advisories)}"
            )
    if passing:
        run_cmd(["git", "checkout", "-B", UPDATE_BRANCH, base_branch], check=True)
        combined = apply_and_check(passing) if not together else apply_updates_clean(passing) or BuildTestResult(True)
        if not combined.passed:
            reset_working_tree()
            run_cmd(["git", "checkout", base_branch], check=True)
            held.extend(HeldUpdate(c, "Passed alone but failed combined with the other updates", combined.error_excerpt) for c in passing)
            passing = []

    if passing:
        has_security = any(c.is_security for c in passing)
        releases = any(c.kind in RELEASE_KINDS for c in passing)
        title = "chore(deps): dependency updates" + (" (security)" if has_security else "")
        run_cmd(["git", "add", "-A"], check=True)
        run_cmd(["git", "commit", "-m", title], check=True)
        head_sha = run_cmd(["git", "rev-parse", "HEAD"], check=True).stdout.strip()
        body = (
            "Automated dependency update, verified with `scripts/check.sh` (core and GTK).\n"
            f"It is merged automatically once `{CI_WORKFLOW_NAME}` passes"
            + (", then the next patch version is tagged and released.\n\n" if releases else "; it changes CI only, so no release follows.\n\n")
            + format_candidate_table(passing) + "\n"
        )
        if held:
            body += "\nHeld back (see the `action-needed` issue): " + ", ".join(f"`{h.candidate.display_name}`" for h in held) + "\n"
        labels = ["dependencies", "automated"] + (["security"] if has_security else [])
        wait_for_cache_warming()
        pr_num = upsert_pr(UPDATE_BRANCH, base_branch, title, body, labels, maintenance_token)
        run_cmd(["git", "checkout", base_branch], check=True)

        if pr_num is None:
            attention.append("Could not open the dependency update PR.")
        else:
            # PRs opened with MAINTENANCE_TOKEN run CI on pull_request; with GITHUB_TOKEN it is dispatched.
            ci_ok, ci_info = wait_for_ci(UPDATE_BRANCH, head_sha, "pull_request" if has_maintenance_token else "workflow_dispatch")
            if not ci_ok:
                attention.append(f"CI did not pass on PR #{pr_num} ({ci_info}); it was left open.")
                run_cmd(["gh", "pr", "comment", str(pr_num), "--body", f"Not merged automatically: CI did not pass ({ci_info})."], check=False)
            else:
                pr_merged, merge_err = merge_pr(pr_num, UPDATE_BRANCH, base_branch, head_sha)
                if not pr_merged:
                    attention.append(f"PR #{pr_num} passed CI but could not be merged (conflict?); it was left open.")
                    run_cmd(["gh", "pr", "comment", str(pr_num), "--body",
                             f"CI passed but the automatic merge failed. Rebase onto `{base_branch}` (the next run does this) or merge by hand.\n\n```text\n{merge_err}\n```"], check=False)
                else:
                    notes.append(f"- Merged PR #{pr_num} with {len(passing)} update(s).")
                    # Tag only once main's build of the merge has passed: that build also saves the
                    # caches under main, which the tag build then restores instead of compiling from
                    # scratch. A push made with GITHUB_TOKEN starts no main build, so nothing to wait for.
                    main_ok, main_info = True, ""
                    if releases and has_maintenance_token:
                        main_ok, main_info = wait_for_ci(base_branch, head_sha, "push")
                    if releases and not main_ok:
                        attention.append(f"Not released: the `{base_branch}` build of {head_sha[:7]} did not pass ({main_info}).")
                    elif releases:
                        tag, err = release(head_sha, has_maintenance_token)
                        if err:
                            attention.append(f"Could not release `{tag}`: {err}")
                        else:
                            notes.append(f"- Tagged `{tag}`; the `{CI_WORKFLOW_NAME}` workflow publishes the release.")

    held_body = None
    if held:
        held_body = (
            "These dependency updates were held back by the weekly maintenance run and need a manual fix. "
            "This issue is updated on every run and closed when nothing is held.\n\n"
            + "\n".join(
                f"### `{h.candidate.display_name}` `{h.candidate.current_version}` → `{h.candidate.new_version}`\n{h.reason}\n"
                + (f"\n<details><summary>Error excerpt</summary>\n\n```text\n{h.details}\n```\n\n</details>\n" if h.details else "")
                for h in held
            )
        )
    if not upsert_tracking_issue(HELD_ISSUE_MARKER, "deps: dependency updates need manual action", held_body, ["action-needed", "dependencies"]):
        attention.append("Could not update the held-updates tracking issue.")

    security_body = None
    if security_lines:
        security_body = (
            "govulncheck reports vulnerabilities that the automated update could not fix. "
            "This issue is updated on every run and closed once they are gone.\n\n" + "\n".join(security_lines)
        )
    # Only close the security issue after a complete scan; a failed lookup must not hide findings.
    if security_body is not None or not attention:
        if not upsert_tracking_issue(SECURITY_ISSUE_MARKER, "security(deps): vulnerabilities need manual action", security_body, ["security", "action-needed"]):
            attention.append("Could not update the security tracking issue.")

    write_github_outputs({"attention": "true" if attention else "false"})
    if held:
        notes.append(f"- Held back {len(held)} update(s); see the `action-needed` issue.")
    summary = report_lines + ["\n### Actions Taken"] + (notes or ["- No PR changes needed."])
    if attention:
        summary += ["\n### Needs Attention"] + [f"- {a}" for a in attention]
    write_summary("\n".join(summary) + "\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
