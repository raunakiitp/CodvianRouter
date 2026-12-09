p = "C:/Users/LOQ/gap-fresh/README.md"
s = open(p, encoding="utf-8", errors="replace").read()
lines = s.split("\n")
out = []
seen = False
for ln in lines:
    if ln.startswith("<<<<<<<") or ln.strip() == "=======" or ln.startswith(">>>>>>>"):
        continue
    if "packages with tests" in ln and "test functions" in ln:
        if seen:
            continue
        seen = True
        ln = ln.replace("6,070", "6,073").replace("6,069", "6,073").replace("6,072", "6,073")
    out.append(ln)
open(p, "w", encoding="utf-8", newline="\n").write("\n".join(out))
print("count lines:", sum(1 for l in out if "packages with tests" in l), "pinned:", sum(1 for l in out if "6,073" in l))
