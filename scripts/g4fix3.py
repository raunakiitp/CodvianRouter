import re
p = "C:/Users/LOQ/gap-fresh/internal/catalog/providers_reference.go"
s = open(p, encoding="utf-8", errors="replace").read()
add = {
  "moonshot": 'https://platform.kimi.ai/console/api-keys',
  "sparkdesk": 'https://console.xfyun.cn',
  "zai": 'https://z.ai/manage-apikey/apikey-list',
}
lines = s.split("\n")
out = []
cur = None
done = set()
for ln in lines:
    m = re.match(r'\s+ID:\s+"([^"]+)"', ln)
    if m:
        cur = m.group(1)
    out.append(ln)
    if re.match(r'\s+Website:\s+"', ln) and cur in add and cur not in done:
        indent = ln[:len(ln) - len(ln.lstrip())]
        out.append(indent + 'KeyCreationURL: "' + add[cur] + '",')
        done.add(cur)
open(p, "w", encoding="utf-8", newline="\n").write("\n".join(out))
print("added:", len(done))
