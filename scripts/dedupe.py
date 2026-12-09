p = "C:/Users/LOQ/gap-fresh/README.md"
s = open(p, encoding="utf-8", errors="replace").read()
lines = s.split("\n")
out = []
seen = False
for ln in lines:
    if "packages with tests" in ln and "test functions" in ln:
        if seen:
            continue
        seen = True
    out.append(ln)
open(p, "w", encoding="utf-8", newline="\n").write("\n".join(out))
print("kept:", sum(1 for l in out if "packages with tests" in l))
