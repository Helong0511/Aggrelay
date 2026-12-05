import os, re

BASE = r"e:\Aggrelay-web\src"
files = []
for root, _, names in os.walk(BASE):
    for n in names:
        if n.endswith('.vue'):
            files.append(os.path.join(root, n))

for path in files:
    with open(path, 'r', encoding='utf-8') as f:
        c = f.read()
    orig = c

    # 计算正确的相对路径
    rel = os.path.relpath(path, BASE).replace('\\', '/')
    depth = rel.count('/')  # e.g. views/Login.vue → depth=1, layouts/MainLayout.vue → depth=1
    correct_prefix = '../' * (depth + 1)  # views/ → '../', layouts/ → '../'

    # 替换 notify import 为正确路径
    c = re.sub(r"from ['\"].*?utils/notify['\"]", f"from '{correct_prefix}utils/notify'", c)

    if c != orig:
        with open(path, 'w', encoding='utf-8') as f:
            f.write(c)
        print(f"Fixed path: {os.path.relpath(path, BASE)} → {correct_prefix}utils/notify")
