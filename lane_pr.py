import json, sys, os
body = open(sys.argv[3], encoding="utf-8").read()
payload = {"head": sys.argv[1], "base": "main", "title": sys.argv[2], "maintainer_can_modify": True, "body": body}
open("PR_PAYLOAD.json", "w").write(json.dumps(payload))
out = os.popen("gh api -X POST repos/raunakiitp/CodvianRouter/pulls --input PR_PAYLOAD.json").read()
try:
    pr = json.loads(out)
    print("PR", pr["number"], pr["html_url"])
except Exception:
    print("FAILED:", out[:300])
os.remove("PR_PAYLOAD.json")
