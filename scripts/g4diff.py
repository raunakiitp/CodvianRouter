import re
g4_v = open("C:/Users/LOQ/AppData/Local/Temp/g4_new.txt", encoding="utf-8", errors="replace").read()
mine = open("C:/Users/LOQ/gap-fresh/internal/catalog/providers_reference.go", encoding="utf-8", errors="replace").read()
def entries_with_kcu(v):
    res = {}
    cur = None
    for ln in v.split("\n"):
        m = re.match(r'\s+ID:\s+"([^"]+)"', ln)
        if m:
            cur = m.group(1)
        if "KeyCreationURL:" in ln and cur:
            if "nil" not in ln and '""' not in ln:
                res[cur] = ln.strip()
    return res
G = entries_with_kcu(g4_v)
M = entries_with_kcu(mine)
missing = {k: v for k, v in G.items() if k not in M or M[k] != v}
print("G4 has", len(G), "mine has", len(M), "missing/diff:", len(missing))
for k, v in sorted(missing.items()):
    print(k, "->", v)
