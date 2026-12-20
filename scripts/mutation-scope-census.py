#!/usr/bin/env python3
"""The measured per-package mutation census (G43, lane C7).

The mutation scope is a set of PACKAGES. The recorded baseline
(config/quality/quality-baseline.json, docs/mutation-baseline.json)
was measured over ONE population - the three packages the baseline
scope names - so a widening must not be compared against it as if the
widened scope were the same population. This script produces the
per-package census that makes the two comparable:

  * the per-package counts of every package in the measured scope, and
  * the widening ledger: what each widening step added to the scope and
    what it did to the scope's aggregate rate.

Usage:
  scripts/mutation-scope-census.py <plan.json> <reports-dir> \
      [--scope config/quality/mutation-scope.json] [--update]

Without --update the script VERIFIES: the census it measures from the
reports must equal the census recorded in the scope file (the recorded
numbers are the measured ones, never estimates) - exact on the mutant
population, tolerant only to a mutant reclassifying into or out of
TIMED OUT between two measurements of the same tree. With --update it
rewrites the recorded census from the measurement, keeps every floor
that was already recorded, and gives a package that has no floor yet
the floor of its FIRST measured rate.
"""
import json
import os
import sys

STATUS_KEYS = ("KILLED", "LIVED", "TIMED OUT", "NOT COVERED", "NOT VIABLE")


def load_plan(path):
    return json.load(open(path, encoding="utf-8"))["include"]


def census_from_reports(plan, reports_dir):
    """The per-package census of the measured scope.

    The attribution is per JOB: a gremlins report carries the bare file
    name, not the package path, so only the plan knows which package a
    report measured.
    """
    per_pkg = {}
    for job in plan:
        name = "mutation-report-%s.json" % job["name"]
        path = os.path.join(reports_dir, name)
        if not os.path.exists(path):
            raise SystemExit("mutation-census: job %s wrote no report (%s missing)"
                             % (job["name"], name))
        doc = json.load(open(path, encoding="utf-8"))
        pkg = job["package"].strip("./")
        counts = per_pkg.setdefault(pkg, {})
        for f in doc.get("files", []):
            for m in f.get("mutations", []):
                st = (m.get("status") or "?").upper()
                counts[st] = counts.get(st, 0) + 1
    census = {}
    for pkg, counts in per_pkg.items():
        killed = counts.get("KILLED", 0)
        lived = counts.get("LIVED", 0)
        census[pkg] = {
            "mutants": sum(counts.values()),
            "killed": killed,
            "lived": lived,
            "timed_out": counts.get("TIMED OUT", 0),
            "not_covered": counts.get("NOT COVERED", 0),
            "not_viable": counts.get("NOT VIABLE", 0),
            "killed_rate_percent": round(100.0 * killed / (killed + lived), 2) if (killed + lived) else 0.0,
        }
    return census


def rate(killed, lived):
    return round(100.0 * killed / (killed + lived), 2) if (killed + lived) else 0.0


def print_census(census, scope=None):
    print("%-34s %8s %8s %8s %8s %8s %9s" %
          ("package", "mutants", "killed", "lived", "timeout", "nocov", "rate"))
    for pkg in sorted(census):
        c = census[pkg]
        print("%-34s %8d %8d %8d %8d %8d %8.2f%%" %
              (pkg, c["mutants"], c["killed"], c["lived"], c["timed_out"],
               c["not_covered"], c["killed_rate_percent"]))
    tk = sum(c["killed"] for c in census.values())
    tl = sum(c["lived"] for c in census.values())
    print("%-34s %8d %8d %8d %8s %8s %8.2f%%" %
          ("TOTAL", sum(c["mutants"] for c in census.values()), tk, tl,
           sum(c["timed_out"] for c in census.values()),
           sum(c["not_covered"] for c in census.values()), rate(tk, tl)))
    if scope:
        base = [p.strip("./") for p in scope["baseline"]["packages"]]
        bk = sum(census[p]["killed"] for p in base if p in census)
        bl = sum(census[p]["lived"] for p in base if p in census)
        print("")
        print("baseline population (%s): killed=%d lived=%d rate=%.2f%% (recorded floor %.2f%%)"
              % (", ".join(base), bk, bl, rate(bk, bl), float(scope["baseline"]["floor_percent"])))


def main(argv):
    if len(argv) < 3:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    plan_path, reports_dir = argv[1], argv[2]
    scope_path = None
    update = False
    for arg in argv[3:]:
        if arg == "--update":
            update = True
        elif arg.startswith("--scope="):
            scope_path = arg.split("=", 1)[1]
        else:
            print("mutation-census: unknown argument %s" % arg, file=sys.stderr)
            return 2
    if scope_path is None:
        scope_path = "config/quality/mutation-scope.json"
    plan = load_plan(plan_path)
    census = census_from_reports(plan, reports_dir)
    scope = json.load(open(scope_path, encoding="utf-8"))
    print_census(census, scope)

    # The packages the PLAN measures must be exactly the packages the
    # scope file declares. The plan is the measured scope and the scope
    # file is its record: a plan that measures a package the scope does
    # not name, or a scope that names a package the plan does not
    # measure, is a hole in the measurement - and a plan that quietly
    # dropped a package is how the measured scope shrinks unnoticed.
    plan_pkgs = {job["package"].strip("./") for job in plan}
    declared = {p.strip("./") for p in scope.get("baseline", {}).get("packages", [])}
    declared |= {p.strip("./") for p in scope.get("packages", {})}
    if plan_pkgs != declared:
        for pkg in sorted(plan_pkgs - declared):
            print("mutation-census: MISMATCH the plan measures %s but %s does not name it"
                  % (pkg, scope_path), file=sys.stderr)
        for pkg in sorted(declared - plan_pkgs):
            print("mutation-census: MISMATCH %s names %s but the plan does not measure it"
                  % (scope_path, pkg), file=sys.stderr)
        return 1

    if not update:
        # VERIFY: the recorded census must be the measured one.
        #
        # What stays EXACT, because it is what the census proves about
        # scope completeness: the plan's packages are exactly the
        # declared packages (checked above), and per package the
        # mutant population (mutants), the not-covered count and the
        # not-viable count match the record mutant for mutant - a
        # shrunken or grown population cannot hide.
        #
        # What is tolerant, and only this: a mutant whose test run
        # crosses the 60 s timeout boundary between two measurements
        # of the SAME tree reclassifies between killed/lived and
        # timed_out. That is runner load, not a test-strength change,
        # and exact equality on timed_out made one such flip fail the
        # census. So the executed bucket (killed+lived+timed_out)
        # must match exactly, and each of killed/lived may move only
        # as far as the timed_out movement explains: killed may drop
        # by at most the timeout increase (flips INTO timeout) and
        # rise by at most the timeout decrease (flips OUT of it), and
        # lived symmetrically. A killed->lived flip with the timeout
        # count unchanged moves lived up with no timeout decrease to
        # explain it and still FAILS. The recorded rate must also be
        # the rate its own recorded counts imply; the floors
        # themselves are enforced by the ratchet, not re-litigated
        # here.
        bad = []
        recorded = dict(scope.get("baseline", {}).get("census", {}))
        for pkg, entry in scope.get("packages", {}).items():
            recorded[pkg.strip("./")] = entry
        for pkg, c in census.items():
            rec = recorded.get(pkg)
            if rec is None:
                bad.append("%s is measured but not recorded in %s" % (pkg, scope_path))
                continue
            for key in ("mutants", "not_covered", "not_viable"):
                if int(rec.get(key, -1)) != int(c[key]):
                    bad.append("%s: recorded %s=%s, measured %s" % (pkg, key, rec.get(key), c[key]))
            rk, rl, rt = (int(rec.get("killed", -1)), int(rec.get("lived", -1)),
                          int(rec.get("timed_out", -1)))
            mk, ml, mt = c["killed"], c["lived"], c["timed_out"]
            if rk + rl + rt != mk + ml + mt:
                bad.append("%s: recorded executed (killed+lived+timed_out)=%d, measured %d"
                           % (pkg, rk + rl + rt, mk + ml + mt))
            dt = mt - rt
            if mk < rk - max(0, dt):
                bad.append("%s: killed fell %d -> %d, more than the timed_out change (%d -> %d) explains"
                           % (pkg, rk, mk, rt, mt))
            if mk > rk + max(0, -dt):
                bad.append("%s: killed rose %d -> %d, more than the timed_out change (%d -> %d) explains"
                           % (pkg, rk, mk, rt, mt))
            if ml > rl + max(0, -dt):
                bad.append("%s: lived rose %d -> %d, more than the timed_out change (%d -> %d) explains - a killed mutant now lives"
                           % (pkg, rl, ml, rt, mt))
            if ml < rl - max(0, dt):
                bad.append("%s: lived fell %d -> %d, more than the timed_out change (%d -> %d) explains"
                           % (pkg, rl, ml, rt, mt))
            if abs(float(rec.get("killed_rate_percent", -1)) - rate(rk, rl)) > 0.005:
                bad.append("%s: recorded rate %s is not the rate its recorded counts imply (%s)"
                           % (pkg, rec.get("killed_rate_percent"), rate(rk, rl)))
        if bad:
            for b in bad:
                print("mutation-census: MISMATCH %s" % b, file=sys.stderr)
                # A workflow-command annotation: the mismatch is then
                # readable through the check-runs annotations API,
                # not only in the job log.
                print("::error title=mutation-census::%s" % b)
            print("::notice title=mutation-census measured::%s"
                  % json.dumps(census, sort_keys=True))
            return 1
        print("")
        print("mutation-census: PASS - the recorded census equals the measured census "
              "(exact on population; tolerant only to timed-out reclassification)")
        return 0

    # UPDATE: rewrite the recorded census from the measurement. The
    # floors are NOT rewritten: a floor is recorded once (the first
    # measured rate) and ratchets from then on.
    scope.setdefault("baseline", {}).setdefault("census", {})
    for pkg in scope["baseline"]["packages"]:
        key = pkg.strip("./")
        if key in census:
            scope["baseline"]["census"][key] = census[key]
    for pkg in list(scope.get("packages", {})):
        key = pkg.strip("./")
        if key not in census:
            print("mutation-census: %s is in the scope but was not measured" % pkg, file=sys.stderr)
            return 1
        entry = scope["packages"][pkg]
        entry.update(census[key])
        entry.setdefault("floor_percent", entry["killed_rate_percent"])
    with open(scope_path, "w", encoding="utf-8") as f:
        json.dump(scope, f, indent=2)
        f.write("\n")
    print("")
    print("mutation-census: wrote the measured census to %s" % scope_path)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
