import os

BASE = r"e:\Aggrelay-web\src"
files = []
for root, _, names in os.walk(BASE):
    for n in names:
        if n.endswith('.vue'):
            files.append(os.path.join(root, n))

for path in files:
    with open(path, 'r', encoding='utf-8') as f:
        c = f.read()
    c2 = c.replace("import {, ElMessageBox } from 'element-plus'", "import { ElMessageBox } from 'element-plus'")
    if c2 != c:
        with open(path, 'w', encoding='utf-8') as f:
            f.write(c2)
        print(f"Fixed: {os.path.relpath(path, BASE)}")
