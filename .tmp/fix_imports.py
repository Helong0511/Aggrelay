import os, re

BASE = r"e:\Aggrelay-web\src"
files = []
for root, _, names in os.walk(BASE):
    for n in names:
        if n.endswith('.vue') or n.endswith('.js'):
            files.append(os.path.join(root, n))

changed = []

for path in files:
    with open(path, 'r', encoding='utf-8') as f:
        content = f.read()
    orig = content

    # Skip if already uses notify
    if "from '../utils/notify'" in content or "from \"../utils/notify\"" in content:
        continue
    if '@/utils/notify' in content:
        continue

    # Skip utility files themselves
    if 'utils' in path.replace('\\', '/') and path.endswith('.js'):
        continue

    # 1. Replace ElMessage.success/warning/error/info → notify.success/warning/error/info
    content = re.sub(r'ElMessage\.success\(', 'notify.success(', content)
    content = re.sub(r'ElMessage\.warning\(', 'notify.warning(', content)
    content = re.sub(r'ElMessage\.error\(', 'notify.error(', content)
    content = re.sub(r'ElMessage\.info\(', 'notify.info(', content)

    # 2. Remove ElMessage import (keep if still used elsewhere like ElMessage.Manual)
    if "import { ElMessage" in content or "import { ElMessage," in content or "import { ElMessage }" in content:
        content = re.sub(r',?\s*ElMessage\b', '', content)
        # If the line became empty or just "import {} ...", remove it
        content = re.sub(r'import \{\s*\}\s*from .*?\n', '', content)

    # 3. Add notify import after last ElMessage/ElMessageBox import line
    if 'notify.' in content:
        # Find last import from element-plus
        lines = content.split('\n')
        last_elemi = -1
        for i, line in enumerate(lines):
            if "from 'element-plus'" in line or 'from "element-plus"' in line:
                last_elemi = i
        if last_elemi >= 0:
            # Determine relative path depth
            rel = os.path.relpath(path, BASE).replace('\\', '/')
            depth = rel.count('/')
            prefix = '../' * (depth + 1)
            lines.insert(last_elemi + 1, f"import notify from '{prefix}utils/notify'")
            content = '\n'.join(lines)

    if content != orig:
        with open(path, 'w', encoding='utf-8') as f:
            f.write(content)
        changed.append(os.path.relpath(path, BASE))

print(f"Changed {len(changed)} files:")
for c in changed: print(f"  {c}")
