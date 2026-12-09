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
    return {k: "\n".join(v) for k, v in entries.items()}
M, G = parse(main_v), parse(g4_v)
changed = 0
out = []
cur = None
for ln in main_v.split("\n"):
    m = re.match(r'\s+ID:\s+"([^"]+)"', ln)
    if m:
        cur = m.group(1)
    kcu = re.search(r"KeyCreationURL:", ln)
    if kcu and cur in G:
        g_lines = [l for l in G[cur].split("\n") if "KeyCreationURL:" in l]
        if g_lines and g_lines[0].strip() != ln.strip():
            out.append(g_lines[0])
            changed += 1
            continue
    out.append(ln)
open("C:/Users/LOQ/gap-fresh/internal/catalog/providers_reference.go","w",encoding="utf-8",newline="\n").write("\n".join(out))
print("updated:", changed)
