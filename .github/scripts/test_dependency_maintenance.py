import os
import tempfile
import subprocess
import unittest
from pathlib import Path
from unittest import mock

import dependency_maintenance

from dependency_maintenance import (
    UpdateCandidate,
    apply_action_updates,
    apply_container_updates,
    attach_vulnerabilities,
    choose_container_tag,
    classify_bump,
    compute_next_patch_tag,
    parse_govulncheck,
    version_gt,
)

SHA_OLD = "3d3c42e5aac5ba805825da76410c181273ba90b1"
SHA_NEW = "a" * 40
DIGEST_OLD = "sha256:" + "1" * 64
DIGEST_NEW = "sha256:" + "2" * 64


class DependencyMaintenanceTests(unittest.TestCase):
    def test_next_patch_tag_keeps_v_prefix_and_has_no_upper_limit(self):
        self.assertEqual("v1.0.0", compute_next_patch_tag([]))
        self.assertEqual("v2.1.2", compute_next_patch_tag(["v2.1.1", "v2.0.0", "repo"]))
        self.assertEqual("v1.2.100", compute_next_patch_tag(["v1.2.99", "v1.2.9"]))
        self.assertEqual("1.0.6", compute_next_patch_tag(["1.0.5", "1.0.4"]))

    def test_versions_compare_semver_pseudo_and_go_toolchain(self):
        self.assertTrue(version_gt("go1.27.6", "go1.27.5"))
        self.assertTrue(version_gt("go1.28.0", "go1.27.10"))
        self.assertFalse(version_gt("go1.27", "go1.27.0"))
        self.assertTrue(version_gt("v0.25.0", "v0.0.0-20210220032951-036812b2e83c"))
        self.assertEqual("minor", classify_bump("go1.27.5", "go1.28.0"))
        self.assertEqual("patch", classify_bump("v0.25.0", "v0.25.1"))
        self.assertEqual("major", classify_bump("v1.9.0", "v2.0.0"))

    def test_container_tag_follows_the_same_series(self):
        fedora = {"latest": "sha256:45", "45": "sha256:45", "46": "sha256:46", "rawhide": "sha256:46", "44": "sha256:44"}
        # 46 is rawhide (not what `latest` points at), so the stable release stays 45
        self.assertEqual("45", choose_container_tag("44", fedora))
        self.assertEqual("45", choose_container_tag("45", fedora))
        arch = {
            "latest": "sha256:b",
            "base": "sha256:b",
            "base-20261206.0.635019": "sha256:b",
            "base-20261129.0.632636": "sha256:a",
            "base-devel-20261206.0.635019": "sha256:c",
        }
        self.assertEqual("base-20261206.0.635019", choose_container_tag("base-20261129.0.632636", arch))

    def test_container_and_action_lines_are_rewritten_in_place(self):
        with tempfile.TemporaryDirectory() as tmp:
            wf = Path(tmp) / "build.yml"
            wf.write_text(
                f"    container: fedora:44@{DIGEST_OLD}\n"
                f"      - uses: actions/checkout@{SHA_OLD} # v7.0.1\n"
                f"        container: archlinux:base-20261129.0.632636@{DIGEST_OLD} # pinned\n",
                encoding="utf-8",
            )
            updates = [
                UpdateCandidate(key="c", kind="container", display_name="fedora", current_version="", new_version="",
                                bump_type="image", target_files=[str(wf)], image="fedora", new_tag="45", new_digest=DIGEST_NEW),
                UpdateCandidate(key="a", kind="github-action", display_name="actions/checkout", current_version="v7.0.1",
                                new_version="v7.1.0", bump_type="minor", target_files=[str(wf)], new_sha=SHA_NEW),
            ]
            self.assertTrue(apply_container_updates(updates))
            self.assertTrue(apply_action_updates(updates))
            self.assertEqual(
                f"    container: fedora:45@{DIGEST_NEW}\n"
                f"      - uses: actions/checkout@{SHA_NEW} # v7.1.0\n"
                f"        container: archlinux:base-20261129.0.632636@{DIGEST_OLD} # pinned\n",
                wf.read_text(encoding="utf-8"),
            )

    def test_govulncheck_findings_mark_security_updates(self):
        stream = """
{"osv": {"id": "GO-2026-6859", "aliases": ["CVE-2026-97054"]}}
{"osv": {"id": "GO-2026-0001", "aliases": []}}
{"osv": {"id": "GO-2026-0002", "aliases": []}}
{"finding": {"osv": "GO-2026-6859", "fixed_version": "v1.27.4", "trace": [{"module": "stdlib", "version": "v1.27.3"}]}}
{"finding": {"osv": "GO-2026-0001", "fixed_version": "v0.26.0", "trace": [{"module": "golang.org/x/sync", "version": "v0.25.0", "package": "golang.org/x/sync/errgroup"}]}}
{"finding": {"osv": "GO-2026-0002", "trace": [{"module": "example.com/nofix", "version": "v1.0.0"}]}}
"""
        vulns, osvs = parse_govulncheck(stream)
        self.assertEqual({"stdlib", "golang.org/x/sync", "example.com/nofix"}, set(vulns))
        toolchain = UpdateCandidate(key="go-toolchain", kind="go-toolchain", display_name="Go toolchain",
                                    current_version="go1.27.3", new_version="go1.27.5", bump_type="patch")
        candidates = [toolchain]
        unfixed = attach_vulnerabilities(candidates, vulns, osvs, "go1.27.3")
        self.assertTrue(toolchain.is_security)
        self.assertEqual("CVE-2026-97054", toolchain.advisories[0]["cves"][0])
        # no newer tag was found for x/sync, so a candidate at the fixed version is added
        sync = next(c for c in candidates if c.key == "golang.org/x/sync")
        self.assertEqual("v0.26.0", sync.new_version)
        self.assertTrue(sync.is_security)
        self.assertEqual(["example.com/nofix"], [u[0] for u in unfixed])

    def test_stdlib_finding_without_toolchain_update_is_reported(self):
        vulns, osvs = parse_govulncheck(
            '{"finding": {"osv": "GO-2026-6859", "fixed_version": "v1.27.4", "trace": [{"module": "stdlib", "version": "v1.27.3"}]}}'
        )
        unfixed = attach_vulnerabilities([], vulns, osvs, "go1.27.3")
        self.assertEqual(1, len(unfixed))
        self.assertIn("standard library", unfixed[0][0])


    def fake_git(self, remote_head: str, fast_forward: bool, calls: list):
        def run(cmd, check=True, env=None):
            calls.append(cmd)
            out, rc = "", 0
            if cmd[:2] == ["git", "rev-parse"]:
                out = remote_head + "\n"
            elif cmd[:2] == ["git", "merge-base"]:
                rc = 0 if fast_forward else 1
            elif cmd[:3] == ["gh", "pr", "view"]:
                out = "MERGED\n"
            return subprocess.CompletedProcess(cmd, rc, out, "")
        return run

    def test_merge_fast_forwards_main_to_the_ci_checked_commit(self):
        calls = []
        with mock.patch.object(dependency_maintenance, "run_cmd", self.fake_git(SHA_NEW, True, calls)):
            ok, err = dependency_maintenance.merge_pr(7, "chore/dependency-updates", "main", SHA_NEW)
        self.assertTrue(ok, err)
        self.assertIn(["git", "push", "origin", f"{SHA_NEW}:refs/heads/main"], calls)
        self.assertIn(["git", "push", "origin", "--delete", "chore/dependency-updates"], calls)
        # never merged through GitHub, which would author the merge with the profile name
        self.assertFalse(any(c[:3] == ["gh", "pr", "merge"] for c in calls))
        self.assertFalse(any("--force" in c for c in calls))

    def test_merge_refuses_when_main_moved_or_branch_changed(self):
        calls = []
        with mock.patch.object(dependency_maintenance, "run_cmd", self.fake_git(SHA_NEW, False, calls)):
            ok, err = dependency_maintenance.merge_pr(7, "chore/dependency-updates", "main", SHA_NEW)
        self.assertFalse(ok)
        self.assertIn("new commits", err)
        calls = []
        with mock.patch.object(dependency_maintenance, "run_cmd", self.fake_git(SHA_OLD, True, calls)):
            ok, err = dependency_maintenance.merge_pr(7, "chore/dependency-updates", "main", SHA_NEW)
        self.assertFalse(ok)
        self.assertIn("CI-checked", err)
        self.assertFalse(any(c[:2] == ["git", "push"] for c in calls))

    def test_release_pushes_a_lightweight_tag(self):
        calls = []

        def run(cmd, check=True, env=None):
            calls.append(cmd)
            out = "v2.1.1\nrepo\n" if cmd[:3] == ["git", "tag", "--list"] else ""
            return subprocess.CompletedProcess(cmd, 0, out, "")

        with mock.patch.object(dependency_maintenance, "run_cmd", run):
            tag, err = dependency_maintenance.release(SHA_NEW, has_token=True)
        self.assertEqual(("v2.1.2", ""), (tag, err))
        self.assertIn(["git", "tag", "v2.1.2", SHA_NEW], calls)
        self.assertIn(["git", "push", "origin", "refs/tags/v2.1.2"], calls)
        self.assertFalse(any(c[:2] == ["gh", "workflow"] for c in calls))

    def test_wait_for_cache_warming_waits_until_every_warm_job_completed(self):
        env = {"WARM_JOBS": "gtk-warm arch-warm", "GITHUB_RUN_ID": "1", "GITHUB_REPOSITORY": "o/r"}
        procs = [
            subprocess.CompletedProcess([], 0, stdout="gtk-warm\tcompleted\narch-warm\tqueued\n", stderr=""),
            subprocess.CompletedProcess([], 0, stdout="gtk-warm\tcompleted\narch-warm\tcompleted\n", stderr=""),
        ]
        with mock.patch.dict(os.environ, env), \
                mock.patch.object(dependency_maintenance, "run_cmd", side_effect=procs) as run, \
                mock.patch.object(dependency_maintenance.time, "sleep"):
            dependency_maintenance.wait_for_cache_warming()
        self.assertEqual(2, run.call_count)


if __name__ == "__main__":
    os.chdir(os.path.dirname(os.path.abspath(__file__)))
    unittest.main()
