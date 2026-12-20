#!/usr/bin/env python3
"""The anchor guard: the floors the mutation gate enforces are checked
against an INDEPENDENT source (G43, lane C7).

The per-package floors live in config/quality/mutation-scope.json - the
very file the ratchet reads. A gate that reads a floor out of the file
the change also edits is SELF-REFERENTIAL: lowering a floor in the same
change that regresses the package makes the gate pass, because the floor
the gate compares against moved down with the measurement.

So the floors the gate enforces are checked against the ANCHOR COMMIT -
the base of the change - whose version of the same files is NOT part of
the change:

  * the base's config/quality/mutation-scope.json holds the per-package
    floors: a floor may NOT be lowered, and an anchored package may NOT
    be removed from the measured scope. A package the base does not know
    is a WIDENING and stays allowed - it must carry its own first
    measured floor;
  * the base's docs/mutation-baseline.json and
    config/quality/quality-baseline.json hold the recorded baseline
    (74.73%) and the baseline POPULATION: the population may not shrink
    (a package may not be dropped from it) and the recorded baseline may
    not be lowered - not in the scope file, not in the quality baseline
    file, and not in both together.

Usage:
  scripts/mutation-scope-anchor.py [--scope PATH] [--quality PATH]
      [--baseline PATH] [--anchor REV]

The anchor is resolved from --anchor, then MUTATION_SCOPE_ANCHOR_COMMIT,
then MUTATION_SCOPE_ANCHOR_REF, then GITHUB_BASE_REF (the base branch
of the pull request), then the merge-base with the default branch. The
CI workflows set the first two explicitly (the pull request's base
commit, or github.event.before on a push) and check out with
fetch-depth: 0, so the base commit is always in the job. A candidate
that resolves to HEAD itself is never accepted for a committed change
(it would anchor the change to itself); resolution steps back to
HEAD^1 instead, which is what a schedule run - no base, no before -
anchors to.

Exit codes:
  0  the floors and the scope match the anchor (widening is allowed)
  1  a floor was lowered, a package was removed, or the baseline
     population changed - the change may not ship as it is
  2  the anchor could not be resolved, or an input is missing
"""
import argparse
import json
import os
import subprocess
import sys

DEFAULT_SCOPE = "config/quality/mutation-scope.json"
DEFAULT_QUALITY = "config/quality/quality-baseline.json"
DEFAULT_BASELINE = "docs/mutation-baseline.json"
EPS = 1e-9


def norm_pkg(pkg):
    """The package path without the leading './' the scope file uses."""
    return str(pkg).strip().lstrip("./").rstrip("/")


def git(args, cwd):
    proc = subprocess.run(["git"] + args, cwd=cwd, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE)
    return proc.returncode, proc.stdout.decode("utf-8", "replace")


def repo_root():
    rc, out = git(["rev-parse", "--show-toplevel"], os.getcwd())
    if rc != 0:
        return None
    return out.strip()


def rel_to_root(root, path):
    """The repo-relative path of a file, so the ANCHOR commit is asked
    for the same path the working tree holds."""
    if os.path.isabs(path):
        try:
            path = os.path.relpath(path, root)
        except ValueError:
            return None
    path = path.replace(os.sep, "/").lstrip("./")
    if path.startswith("../"):
        return None
    return path


def load_json(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def anchor_json(root, anchor, rel_path):
    """The anchor commit's version of a file, or None when the anchor
    does not carry it (a file the anchor never had)."""
    if not rel_path:
        return None
    rc, out = git(["show", "%s:%s" % (anchor, rel_path)], root)
    if rc != 0 or not out.strip():
        return None
    try:
        return json.loads(out)
    except ValueError:
        return None


def resolve_anchor(root, explicit, watched_paths=()):
    """The commit the floors are anchored to: the base of the change.

    A candidate that resolves to HEAD itself is the change anchoring
    ITSELF - its scope file is part of the change, so a floor lowered
    in that commit would pass. That is exactly what a push or schedule
    event produces when the workflow passes only the pull-request base
    (empty outside a pull request): the merge-base of a pushed default
    branch with itself is HEAD. So a HEAD candidate is accepted ONLY
    when the working tree's watched files differ from HEAD (an
    uncommitted change, whose anchor files are genuinely not part of
    it); otherwise resolution steps back to HEAD^1, the commit before
    the change - on a push event that is the pre-push tip
    (github.event.before, which the workflows now pass explicitly),
    and on a schedule it is the previous commit on the branch. An
    all-zero revision (a push that creates a branch) names no commit
    and is skipped.
    """
    rc, out = git(["rev-parse", "--verify", "--quiet", "HEAD^{commit}"], root)
    head = out.strip() if rc == 0 else None

    def usable(sha):
        if not sha:
            return False
        if sha != head:
            return True
        # HEAD as its own anchor: usable only for an uncommitted
        # change - the watched files in the working tree must differ
        # from HEAD's versions.
        for path in watched_paths:
            rc_cat, _ = git(["cat-file", "-e", "%s:%s" % (head, path)], root)
            if rc_cat != 0:
                if os.path.isfile(os.path.join(root, path)):
                    return True
                continue
            rc_diff, _ = git(["diff", "--quiet", head, "--", path], root)
            if rc_diff == 1:
                return True
        return False

    tries = []
    if explicit:
        tries.append(explicit)
    env_commit = os.environ.get("MUTATION_SCOPE_ANCHOR_COMMIT", "").strip()
    if env_commit:
        tries.append(env_commit)
    env_ref = os.environ.get("MUTATION_SCOPE_ANCHOR_REF", "").strip()
    if env_ref:
        tries.append(env_ref)
    base_ref = os.environ.get("GITHUB_BASE_REF", "").strip()
    if base_ref:
        tries.append("origin/" + base_ref)
        tries.append(base_ref)
    for rev in tries:
        if set(rev) <= {"0"}:
            continue  # an all-zero sha (branch-creating push) names no commit
        rc, out = git(["rev-parse", "--verify", "--quiet", rev + "^{commit}"], root)
        if rc == 0 and out.strip() and usable(out.strip()):
            return out.strip(), rev
    # The fallback: the merge-base with the default branch. On a branch
    # that is not a pull request this is the closest common ancestor.
    for ref in ("origin/HEAD", "origin/main"):
        rc, out = git(["merge-base", "HEAD", ref], root)
        if rc == 0 and out.strip() and usable(out.strip()):
            return out.strip(), "merge-base HEAD %s" % ref
    # A push or schedule run on the default branch: HEAD is the change
    # itself, so the independent source is the commit before it.
    if head:
        rc, out = git(["rev-parse", "--verify", "--quiet", "HEAD^1^{commit}"], root)
        if rc == 0 and out.strip():
            return out.strip(), "HEAD^1 (the commit before the change)"
    return None, None


def floor_of(entry):
    if not isinstance(entry, dict):
        return None
    value = entry.get("floor_percent")
    if value is None:
        return None
    try:
        return float(value)
    except (TypeError, ValueError):
        return None


def pkg_map(scope):
    """The scope file's per-package entries, keyed by the package path
    without the leading './'."""
    out = {}
    for key, entry in (scope.get("packages") or {}).items():
        out[norm_pkg(key)] = entry
    return out


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.strip().splitlines()[0])
    ap.add_argument("--scope", default=DEFAULT_SCOPE)
    ap.add_argument("--quality", default=DEFAULT_QUALITY)
    ap.add_argument("--baseline", default=DEFAULT_BASELINE)
    ap.add_argument("--anchor", default=None,
                    help="the commit the floors are anchored to (default: "
                         "the environment, then the merge-base with the "
                         "default branch)")
    args = ap.parse_args(argv[1:])

    root = repo_root()
    if not root:
        print("mutation-anchor: not inside a git repository", file=sys.stderr)
        return 2
    os.chdir(root)

    for path in (args.scope, args.quality):
        if not os.path.isfile(path):
            print("mutation-anchor: %s is missing" % path, file=sys.stderr)
            return 2

    scope = load_json(args.scope)
    quality = load_json(args.quality)
    baseline = load_json(args.baseline) if os.path.isfile(args.baseline) else None

    watched = [rel_to_root(root, args.scope) or DEFAULT_SCOPE,
               rel_to_root(root, args.quality) or DEFAULT_QUALITY,
               rel_to_root(root, args.baseline) or DEFAULT_BASELINE]
    anchor, anchor_rev = resolve_anchor(root, args.anchor, watched)
    if not anchor:
        print("mutation-anchor: no anchor commit could be resolved - the "
              "floors have no independent source to check against. Set "
              "MUTATION_SCOPE_ANCHOR_COMMIT or check out with "
              "fetch-depth: 0.", file=sys.stderr)
        return 2

    scope_rel = rel_to_root(root, args.scope) or DEFAULT_SCOPE
    quality_rel = rel_to_root(root, args.quality) or DEFAULT_QUALITY
    baseline_rel = rel_to_root(root, args.baseline) or DEFAULT_BASELINE
    anchor_scope = anchor_json(root, anchor, scope_rel)
    anchor_quality = anchor_json(root, anchor, quality_rel)
    anchor_baseline = anchor_json(root, anchor, baseline_rel)

    violations = []

    # 1. The recorded baseline may not be lowered. The anchor's
    #    docs/mutation-baseline.json and config/quality/quality-baseline.json
    #    hold it; the strictest of the two is the floor.
    anchor_floors = []
    if anchor_baseline and anchor_baseline.get("killed_rate_percent") is not None:
        anchor_floors.append(("docs/mutation-baseline.json",
                              float(anchor_baseline["killed_rate_percent"])))
    if anchor_quality:
        metric = anchor_quality.get("metrics", {}).get("mutation_killed_rate_percent", {})
        if metric.get("measured") and metric.get("value") is not None:
            anchor_floors.append(("config/quality/quality-baseline.json",
                                  float(metric["value"])))
    scope_floor = float(scope.get("baseline", {}).get("floor_percent", 0.0))
    if anchor_floors:
        source, anchor_floor = max(anchor_floors, key=lambda row: row[1])
        if scope_floor < anchor_floor - EPS:
            violations.append(
                "the scope file's baseline floor %.2f%% is below the recorded "
                "baseline %.2f%% the anchor commit %s holds in %s - the "
                "recorded baseline may not be lowered"
                % (scope_floor, anchor_floor, anchor[:12], source))

    # 2. The scope file's baseline floor and the quality baseline file's
    #    value must agree: a one-sided drift is a drift.
    metric = quality.get("metrics", {}).get("mutation_killed_rate_percent", {})
    if not metric.get("measured") or metric.get("value") is None:
        violations.append("%s carries no measured mutation_killed_rate_percent"
                          % args.quality)
    elif abs(float(metric["value"]) - scope_floor) > EPS:
        violations.append(
            "the scope file's baseline floor %.2f%% does not match %s "
            "(%.2f%%) - the recorded baseline must not drift"
            % (scope_floor, args.quality, float(metric["value"])))

    # 3. The baseline POPULATION is pinned by the anchor: the recorded
    #    baseline was measured over it, so a package may not be dropped
    #    from it (that would shrink the population the floor covers).
    pinned = set()
    if anchor_baseline:
        pinned |= {norm_pkg(p) for p in anchor_baseline.get("packages", [])}
    if anchor_scope:
        pinned |= {norm_pkg(p) for p in
                   anchor_scope.get("baseline", {}).get("packages", [])}
    declared_population = {norm_pkg(p) for p in
                           scope.get("baseline", {}).get("packages", [])}
    if pinned and declared_population != pinned:
        removed = sorted(pinned - declared_population)
        added = sorted(declared_population - pinned)
        detail = []
        if removed:
            detail.append("removed " + ", ".join(removed))
        if added:
            detail.append("added " + ", ".join(added))
        violations.append(
            "the baseline population was changed (%s) - the population the "
            "recorded baseline was measured over is pinned by the anchor "
            "commit %s and may not shrink" % ("; ".join(detail), anchor[:12]))

    # 4. An anchored package's floor may not be lowered, and an anchored
    #    package may not be removed from the measured scope.
    anchored = pkg_map(anchor_scope) if anchor_scope else {}
    current = pkg_map(scope)
    for pkg in sorted(anchored):
        entry = current.get(pkg)
        if entry is None:
            violations.append(
                "%s was removed from the measured scope - the scope may "
                "widen, it may not shrink" % pkg)
            continue
        new_floor = floor_of(entry)
        old_floor = floor_of(anchored[pkg])
        if new_floor is None:
            violations.append("%s carries no floor_percent - every measured "
                              "package needs its own floor" % pkg)
        elif old_floor is not None and new_floor < old_floor - EPS:
            violations.append(
                "the floor of %s was lowered from %.2f%% to %.2f%% - a floor "
                "may be raised, never lowered"
                % (pkg, old_floor, new_floor))

    # 5. A package the anchor does not know is a WIDENING: it is allowed,
    #    but it must carry its own first measured floor.
    for pkg in sorted(current):
        if pkg in anchored:
            continue
        if floor_of(current[pkg]) is None:
            violations.append(
                "%s is a new package and carries no floor_percent - a "
                "widening must record the package's first measured floor"
                % pkg)

    # 6. Every declared package must exist in the tree: a package path
    #    that does not resolve measures nothing.
    for pkg in sorted(declared_population | set(current)):
        if not os.path.isdir(pkg):
            violations.append("%s has no directory in the tree - the "
                              "measured scope names a package that does not "
                              "exist" % pkg)

    print("mutation-anchor: anchor commit %s (%s)" % (anchor[:12], anchor_rev))
    if anchor_scope is None:
        print("mutation-anchor: the anchor carries no %s - every floor in "
              "this change is a first measured one (a widening)"
              % scope_rel)
    if violations:
        for v in violations:
            print("mutation-anchor: FAIL - %s" % v, file=sys.stderr)
        return 1
    print("mutation-anchor: PASS - no floor was lowered, no package was "
          "removed from the measured scope, and the baseline population and "
          "the recorded baseline are unchanged")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
