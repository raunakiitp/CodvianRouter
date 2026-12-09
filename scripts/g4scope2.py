import re
main_v = open("C:/Users/LOQ/AppData/Local/Temp/g4_main.txt", encoding="utf-8", errors="replace").read()
g4_v = open("C:/Users/LOQ/AppData/Local/Temp/g4_new.txt", encoding="utf-8", errors="replace").read()
def parse(v):
    entries = {}
    cur = None
    for ln in v.split("\n"):
        m = re.match(r'\s+ID:\s+"([^"]+)"', ln)
        if m:
            cur = m.group(1)
            entries[cur] = []
        if cur is not None:
            entries[cur].append(ln)
    return {k: v for k, v in entries.items()}
G = parse(g4_v)
out = []
cur = None
inserted = 0
for ln in main_v.split("\n"):
    m = re.match(r'\s+ID:\s+"([^"]+)"', ln)
    if m:
        cur = m.group(1)
    out.append(ln)
    is_website = bool(re.match(r'\s+Website:\s+"', ln))
    if is_website and cur in G:
        gl = [l for l in G[cur] if "KeyCreationURL:" in l]
        if gl and "nil" not in gl[0] and '""' not in gl[0]:
            if not any("KeyCreationURL:" in l for l in out if l in G[cur]):
                out.append(gl[0])
                inserted += 1
open("C:/Users/LOQ/gap-fresh/internal/catalog/providers_reference.go","w",encoding="utf-8",newline="\n").write("\n".join(out))
print("inserted:", inserted)
