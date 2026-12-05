import os

BASE = r"e:\Aggrelay-web\src"

# views/ 和 layouts/ 下的 .vue 文件都应该用 '../utils/notify'
# 但脚本错误写成了 '../../utils/notify'
import glob
vue_files = glob.glob(os.path.join(BASE, '**', '*.vue'), recursive=True)

for path in vue_files:
    with open(path, 'r', encoding='utf-8') as f:
        c = f.read()
    c2 = c.replace("from '../../utils/notify'", "from '../utils/notify'")
    c2 = c2.replace('from "../../utils/notify"', 'from "../utils/notify"')
    if c2 != c:
        with open(path, 'w', encoding='utf-8') as f:
            f.write(c2)
        print(f"Fixed: {os.path.relpath(path, BASE)}")
