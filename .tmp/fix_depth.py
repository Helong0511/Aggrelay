import glob

for path in glob.glob(r"e:\Aggrelay-web\src\views\*.vue") + glob.glob(r"e:\Aggrelay-web\src\layouts\*.vue"):
    with open(path, 'r', encoding='utf-8') as f:
        c = f.read()
    c2 = c.replace("from '../../utils/notify'", "from '../utils/notify'")
    c2 = c2.replace('from "../../utils/notify"', 'from "../utils/notify"')
    if c2 != c:
        with open(path, 'w', encoding='utf-8') as f:
            f.write(c2)
        print(f"Fixed: {path.split(chr(92))[-1]}")
