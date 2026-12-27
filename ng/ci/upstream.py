#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Replay the NG delta in an isolated Git index. No upstream code executes here."""
from __future__ import annotations

import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

REPO = "alfanick/alertmanager-ng"
UPSTREAM = "prometheus/alertmanager"
REMOTE = f"https://github.com/{UPSTREAM}.git"
VERSION = re.compile(r"v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)")
SHA = re.compile(r"[0-9a-f]{40}")


def run(*args, data=None, env=None):
    return subprocess.run(args, input=data, env=env, stdout=subprocess.PIPE, check=True).stdout


def git(*args, **kwargs):
    return run("git", "-c", "core.hooksPath=/dev/null", *args, **kwargs).decode().strip()


def gh(*args):
    return run("gh", *args).decode().strip()


def version(tag):
    m = VERSION.fullmatch(tag)
    if not m:
        raise ValueError(f"Expected a stable vX.Y.Z release, received {tag!r}")
    return tuple(map(int, m.groups()))


def classification(old, new):
    a, b = version(old), version(new)
    if b <= a:
        return "skip"
    return "patch" if a[:2] == b[:2] else "review"


def bump(edition):
    major, minor, patch = version("v" + edition)
    return f"{major}.{minor}.{patch + 1}"


def put_file(env, path, text):
    obj = git("hash-object", "-w", "--stdin", data=text.encode(), env=env)
    git("update-index", "--add", "--cacheinfo", f"100644,{obj},{path}", env=env)


def conflicts(env):
    return git("diff", "--cached", "--name-only", "--diff-filter=U", env=env).splitlines()


def replay(old, head, new, tag, edition):
    """Rebase the net delta and keep both source histories without force-pushing."""
    with tempfile.TemporaryDirectory() as tmp:
        env = {**os.environ, "GIT_INDEX_FILE": os.path.join(tmp, "index")}
        git("read-tree", new, env=env)
        # Archive upstream Actions data without ever activating those workflows.
        paths = run("git", "ls-files", "-z", "--", ".github/workflows", env=env)
        if paths:
            git("update-index", "--force-remove", "-z", "--stdin", data=paths, env=env)
            git("read-tree", "--prefix=ng/upstream-workflows/", f"{new}:.github/workflows", env=env)
        change = run("git", "diff", "--no-ext-diff", "--binary", "--full-index", "--no-renames",
                     old, head, "--", ".", ":(exclude).github/workflows", ":(exclude)ng/upstream-workflows")
        if change:
            applied = subprocess.run(["git", "apply", "--cached", "--3way", "--whitespace=nowarn"],
                                     input=change, env=env, capture_output=True)
            if applied.returncode:
                bad = conflicts(env)
                if not bad:
                    raise RuntimeError(applied.stderr.decode(errors="replace")[-1000:])
                return None, bad
        git("read-tree", "--prefix=.github/workflows/", f"{head}:.github/workflows", env=env)
        put_file(env, "ng/UPSTREAM", f"{tag} {new}\n")
        put_file(env, "ng/VERSION", f"{bump(edition)}\n")
        tree = git("write-tree", env=env)
        return tree, []


def commit(tree, head, new, title):
    args = ["commit-tree", tree, "-p", head]
    if new:
        args += ["-p", new]
    args += ["-m", title]
    bot = {"NAME": "github-actions[bot]", "EMAIL": "41898282+github-actions[bot]@users.noreply.github.com"}
    identity = {f"GIT_{role}_{key}": val for role in ("AUTHOR", "COMMITTER") for key, val in bot.items()}
    return git(*args, env={**os.environ, **identity})


def output(**kwargs):
    with Path(os.environ["GITHUB_OUTPUT"]).open("a") as stream:
        for key, value in kwargs.items():
            print(f"{key}={value}", file=stream)


def publish_candidate(tag, name, branch, revision, report):
    api = f"repos/{REPO}/pulls"
    # A previous attempt may have left the same branch or open review. Never
    # replace someone else's changes, closed PR or ref with a force push.
    prs = json.loads(gh("api", f"{api}?state=all&head=alfanick:{branch}&base=main"))
    if prs:
        print(f"Already proposed {tag}: {prs[0]['html_url']}")
        if prs[0]["state"] != "open":
            return None
    remote = git("ls-remote", "origin", f"refs/heads/{branch}")
    if remote:
        git("fetch", "--no-tags", "origin", f"refs/heads/{branch}")
        prior = git("rev-parse", "FETCH_HEAD")
        if (git("show", "-s", "--format=%T %P", prior) != git("show", "-s", "--format=%T %P", revision)
                or (prs and prior != prs[0]["head"]["sha"])):
            print("Proposal or base changed. Leave the existing branch for manual review.")
            return None
        revision = prior
        if prs:
            return prs[0]["number"], revision
    elif prs:
        raise RuntimeError(f"Open proposal without a branch: {branch}")
    else:
        git("-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential",
            "push", "origin", f"{revision}:refs/heads/{branch}")
    pr = json.loads(gh("api", api, "-f", "head="+branch, "-f", "base=main", "-f", "title="+name, "-f", "body="+report))
    print(pr["html_url"])
    return pr["number"], revision


def plan(nightly=False):
    oldtag, old = Path("ng/UPSTREAM").read_text().split()
    edition = Path("ng/VERSION").read_text().strip()
    head = git("rev-parse", "HEAD")
    if not SHA.fullmatch(old):
        raise ValueError("Missing pinned upstream commit")
    version(oldtag)
    git("merge-base", "--is-ancestor", old, head)
    if nightly:
        remote = "refs/heads/main"
        mode = "test"
    else:
        release = json.loads(gh("api", f"repos/{UPSTREAM}/releases/latest"))
        tag = release["tag_name"]
        if release["draft"] or release["prerelease"]:
            raise ValueError("Expected published stable release")
        mode = classification(oldtag, tag)
        if mode == "skip":
            print("Pinned base already up to date.")
            return
        remote = "refs/tags/" + tag
    git("fetch", "--no-tags", REMOTE, remote)
    new = git("rev-parse", "FETCH_HEAD^{commit}")
    if nightly:
        tag = "main"
    else:
        if git("show", new+":VERSION") != tag[1:]:
            raise ValueError("Release tag and source version differ")
        if new != gh("api", f"repos/{UPSTREAM}/commits/{tag}", "--jq", ".sha"):
            raise ValueError("Release identity changed during checkout")
    if new == old:
        return
    tree, bad = replay(old, head, new, tag, edition)
    name = f"Rebase Alertmanager NG onto {tag}"
    if nightly:
        if bad:
            # Development head can diverge from the release branch. Make
            # drift visible without marking independent stable runs as failed.
            print("::warning::Upstream development replay needs review")
            with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as summary:
                summary.write("### Upstream development conflicts\n\n")
                summary.write("\n".join(f"- `{path}`" for path in bad) + "\n")
            return
        output(revision=commit(tree, head, new, name))
        return
    details = f"[Upstream comparison](https://github.com/{UPSTREAM}/compare/{old}...{new})\n\n"
    protected = git("diff", "--name-only", head, tree or new, "--", ".github", "ng/ci", "ng/signing-key.asc",
                    "Dockerfile.ng", "ng/integration", "LICENSE", "NOTICE", "COPYRIGHT.txt", ".gitattributes", ".gitmodules")
    if protected:
        mode = "review"
        details += "Sensitive paths changed. Review required.\n\n"
    if bad:
        mode = "conflict"
        name = f"Resolve Alertmanager {tag} rebase conflicts"
        details += "This tracking PR does not update the pin. Resolve the following files before merging.\n\n"
        details += "\n".join(f"- `{s}`" for s in bad)
        details += f"\n\nReproduce with `git fetch {REMOTE} {tag}` and `git merge FETCH_HEAD` in a clean NG branch.\n"
        with tempfile.TemporaryDirectory() as tmp:
            env = {**os.environ, "GIT_INDEX_FILE": os.path.join(tmp, "index")}
            git("read-tree", head, env=env)
            put_file(env, f"ng/conflicts/{tag}.md", details)
            tree = git("write-tree", env=env)
    elif mode == "patch":
        details += "Eligible for automatic merge and publication after full NG validation."
    else:
        details += "Review this upgrade manually. Successful tests alone will not publish it."
    branch = f"automation/upstream-{tag}"
    rev = commit(tree, head, None if bad else new, name)
    opened = publish_candidate(tag, name, branch, rev, details)
    if opened:
        number, candidate = opened
        output(mode=mode, revision=candidate, pr=number)


if __name__ == "__main__":
    if os.environ.get("GITHUB_REPOSITORY") != REPO or os.environ.get("GITHUB_REF") != "refs/heads/main":
        raise SystemExit("Only available from the project's default branch")
    plan("--nightly" in sys.argv)
