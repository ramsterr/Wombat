#!/usr/bin/env python3
"""Update the wombat Homebrew formula in a tap.

The formula builds the current main branch with update.sh, so Homebrew installs
the same Go binary and opentui frontend as every other install path. The pinned
copy of update.sh at the release commit gives Homebrew a stable SHA-256.

Used by .github/workflows/release.yml and .github/workflows/tap.yml:

    update-tap.py --tap ramsterr/homebrew-wombat --version 0.3.0 --commit <sha>

The token comes from HOMEBREW_TAP_TOKEN (a fine-grained PAT with contents:
write on the tap repository) or GITHUB_TOKEN.
"""

from __future__ import annotations

import argparse
import hashlib
import os
import shutil
import subprocess
import sys
import tempfile
import urllib.request

FORMULA_PATH = "Formula/wombat.rb"

TEMPLATE = '''class Wombat < Formula
  desc "A lightweight coding agent for the terminal"
  homepage "https://github.com/ramsterr/Wombat"
  url "https://raw.githubusercontent.com/ramsterr/Wombat/{commit}/update.sh"
  version "{version}"
  sha256 "{sha256}"
  license "MIT"

  depends_on "go" => :build
  depends_on "node"

  def install
    ENV["WOMBAT_REPO"] = "https://github.com/ramsterr/Wombat.git"
    ENV["WOMBAT_REF"] = "main"
    ENV["WOMBAT_SRC"] = buildpath/"src"
    ENV["WOMBAT_BIN_DIR"] = buildpath/"out/bin"
    ENV["WOMBAT_HOME"] = buildpath/"out/home"
    ENV["WOMBAT_SKIP_PATH_CHECK"] = "1"
    ENV["GOCACHE"] = buildpath/".cache/go-build"
    ENV["GOMODCACHE"] = buildpath/".cache/go-mod"
    ENV["GOTELEMETRY"] = "off"
    ENV["npm_config_cache"] = buildpath/".cache/npm"
    system "sh", "update.sh"
    bin.install "out/bin/wombat"
    (share/"wombat/tui").install "out/home/ui/app.mjs"
    (share/"wombat/native").install Dir["out/home/native/*"]
  end

  def caveats
    <<~EOS
      Wombat is built from the current main branch when Homebrew installs it,
      so this formula ships the same opentui frontend as update.sh. Run
      `brew reinstall wombat` to rebuild from the latest main.
    EOS
  end

  test do
    assert_match "wombat ", shell_output("#{{bin}}/wombat version")
  end
end
'''


def run(args: list[str], cwd: str | None = None) -> str:
    result = subprocess.run(
        args,
        cwd=cwd,
        check=True,
        capture_output=True,
        text=True,
    )
    return result.stdout


def basic_auth(token: str) -> str:
    import base64

    return base64.b64encode(f"x-access-token:{token}".encode()).decode()


def fetch_update_sha256(commit: str, token: str) -> str:
    url = f"https://raw.githubusercontent.com/ramsterr/Wombat/{commit}/update.sh"
    request = urllib.request.Request(url)
    if token:
        request.add_header("Authorization", f"token {token}")
    with urllib.request.urlopen(request, timeout=60) as response:
        return hashlib.sha256(response.read()).hexdigest()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--tap", required=True, help="owner/tap repository")
    parser.add_argument("--version", required=True)
    parser.add_argument("--commit", required=True, help="commit the formula pins update.sh to")
    parser.add_argument("--message", default="")
    args = parser.parse_args()

    token = (os.environ.get("HOMEBREW_TAP_TOKEN") or os.environ.get("GITHUB_TOKEN") or "").strip()
    if not token:
        raise SystemExit("HOMEBREW_TAP_TOKEN is not set in this repository")

    sha256 = fetch_update_sha256(args.commit, token)
    formula = TEMPLATE.format(commit=args.commit, version=args.version, sha256=sha256)

    owner, repo = args.tap.split("/", 1)
    workdir = tempfile.mkdtemp(prefix="wombat-tap-")
    try:
        base = os.environ.get("TAP_REPO_URL", "").strip()
        # Pass the token as an Authorization header instead of embedding it in
        # the URL: a stray newline or an escaped character in the secret would
        # otherwise break authentication.
        auth = ["-c", f"http.extraHeader=Authorization: Basic {basic_auth(token)}"]
        if base:
            url = base
        else:
            url = f"https://github.com/{owner}/{repo}.git"
        print(f"checking access to {owner}/{repo}")
        try:
            run(["git", "-c", f"http.extraHeader=Authorization: Basic {basic_auth(token)}",
                 "ls-remote", "--heads", url])
        except subprocess.CalledProcessError as error:
            sys.stderr.write(error.stderr or "")
            raise SystemExit(
                f"cannot read {owner}/{repo} with HOMEBREW_TAP_TOKEN. The token needs "
                "read access to the tap repository; check that it exists, has not "
                "expired, and was pasted without extra characters"
            ) from error
        print(f"cloning {owner}/{repo}")
        run(["git", *auth, "clone", "--depth", "1", url, workdir])
        run(["git", "config", "user.name", "wombat-release-bot"], cwd=workdir)
        run(["git", "config", "user.email", "wombat@localhost"], cwd=workdir)

        target = os.path.join(workdir, FORMULA_PATH)
        os.makedirs(os.path.dirname(target), exist_ok=True)
        previous = ""
        if os.path.exists(target):
            with open(target, encoding="utf-8") as handle:
                previous = handle.read()
        if previous == formula:
            print(f"{owner}/{repo}/{FORMULA_PATH} is already at {args.version}")
            return 0
        with open(target, "w", encoding="utf-8") as handle:
            handle.write(formula)

        run(["git", *auth, "add", FORMULA_PATH], cwd=workdir)
        run(
            ["git", "commit", "-m", args.message or f"wombat {args.version}"],
            cwd=workdir,
        )
        try:
            run(["git", *auth, "push", "origin", "HEAD"], cwd=workdir)
        except subprocess.CalledProcessError as error:
            sys.stderr.write(error.stderr or "")
            raise SystemExit(
                f"cannot push to {owner}/{repo}. The token needs write access "
                "(fine-grained PAT: Contents -> Read and write on the tap repository)"
            ) from error
        print(f"updated {owner}/{repo}/{FORMULA_PATH} to {args.version}")
    except subprocess.CalledProcessError as error:
        sys.stderr.write(error.stdout or "")
        sys.stderr.write(error.stderr or "")
        raise SystemExit(f"git failed: {error}") from error
    finally:
        shutil.rmtree(workdir, ignore_errors=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
