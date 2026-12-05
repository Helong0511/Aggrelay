import os, glob

BASE = r"e:\Aggrelay-web\src"

vue_files = glob.glob(os.path.join(BASE, '**', '*.vue'), recursive=True)

for path in vue_files:
    with open(path, 'r', encoding='utf-8') as f:
        content = f.read()
    orig = content

    # Skip if already imports notify
    if "import notify from" in content:
        continue
    # Skip if doesn't use notify
    if 'notify.' not in content:
        continue

    # Find correct relative path
    rel = os.path.relpath(path, BASE).replace('\\', '/')
    depth = rel.count('/')
    prefix = '../' * (depth + 1)

    # Find last import line and insert after it
    lines = content.split('\n')
    last_import = -1
    for i, line in enumerate(lines):
        stripped = line.strip()
        if stripped.startswith('import ') and ('from ' in stripped or 'from\t' in stripped):
            last_import = i
    if last_import >= 0:
        lines.insert(last_import + 1, f"import notify from '{prefix}utils/notify'")
        content = '\n'.join(lines)

    if content != orig:
        with open(path, 'w', encoding='utf-8') as f:
            f.write(content)
        print(f"Added notify import: {os.path.relpath(path, BASE)} (prefix={prefix})")
