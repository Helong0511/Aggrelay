// G10 供应链完整性与制品信任链门禁。
//
// 与 G7 的区别：G7 校验「加固编译参数齐全 + 部署前七类校验存在」，
// G10 校验「摘要被同时改写」这一具体攻击是否被真正拦截，以及
// cosign keyless 签名 / 验签 / SLSA provenance 的静态链路是否闭合。
//
// 本门禁包含两类真实执行证据：
//   1) 对四个 shell 脚本执行 bash -n 语法检查；
//   2) 构造临时产物目录，正向传入带外摘要、负向同时篡改清单与二进制后重放旧摘要，
//      断言 verify-artifacts.sh 能识别并拒绝。
// 但本门禁不打开网络、不调用 cosign、不生成真实 Go 二进制，
// 因此不证明 Sigstore 在线验签或目标机加固效果。
import test from "node:test";
import assert from "node:assert/strict";
import { readFile, readdir, mkdir, mkdtemp, writeFile, rm } from "node:fs/promises";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

const scripts = {
  "secure-build.sh": "scripts/linux/secure-build.sh",
  "verify-artifacts.sh": "scripts/linux/verify-artifacts.sh",
  "sign-artifacts.sh": "scripts/linux/sign-artifacts.sh",
  "verify-signatures.sh": "scripts/linux/verify-signatures.sh"
};

const buildSh = await read(scripts["secure-build.sh"]);
const verifySh = await read(scripts["verify-artifacts.sh"]);
const signSh = await read(scripts["sign-artifacts.sh"]);
const verifySigSh = await read(scripts["verify-signatures.sh"]);
const releaseYml = await read(".github/workflows/release-signing.yml");
const qualityYml = await read(".github/workflows/quality.yml");
const makefile = await read("Makefile");
const spec = await read("docs/standards/部署安全与代码保护规范.md");
const gatesDoc = await read("docs/standards/阶段门禁.md");

const sha256 = (input) => createHash("sha256").update(input).digest("hex");

test("G10-01 四个脚本均通过 bash -n 真实语法检查", () => {
  for (const [name, relative] of Object.entries(scripts)) {
    const result = spawnSync("bash", ["-n", relative], { cwd: root, encoding: "utf8" });
    assert.ok(!result.error, `${name}: 无法执行 bash -n（${result.error}）`);
    assert.equal(result.status, 0, `${name} 语法错误: ${result.stderr}`);
  }
});

test("G10-02 构建脚本产出带外摘要，且明确声明同目录文件不是信任根", () => {
  assert.match(buildSh, /sha256sum "\$OUT\/SHA256SUMS"/, "未计算清单自身的 SHA-256");
  assert.match(buildSh, /CHECKSUM-ANCHOR\.txt/);
  assert.match(buildSh, /checksums_sha256=/);
  assert.match(buildSh, /本文件不是信任锚/, "必须明确否定同目录文件作为信任根");
  assert.match(buildSh, /制品仓库之外/, "必须声明摘要去向为带外通道");
  assert.match(buildSh, /LC_ALL=C sha256sum/, "清单顺序必须与区域设置无关");
  // 构建脚本不得自行签名：签名职责独立，避免在同一进程里自签自证。
  assert.ok(!/cosign sign-blob/.test(buildSh), "secure-build.sh 不得自行签名");
});

test("G10-03 部署前校验先验证带外信任锚，再执行 sha256sum -c", () => {
  assert.match(verifySh, /--expected-checksums-digest/);
  assert.match(verifySh, /\^\[0-9a-f\]\{64\}\$/, "带外摘要必须严格校验 64 位十六进制");
  const anchor = verifySh.indexOf("带外信任锚");
  const check = verifySh.indexOf("sha256sum -c SHA256SUMS");
  assert.ok(anchor > 0 && check > anchor,
    "必须先证明清单未被改写，再用清单校验二进制，顺序颠倒会使 N-06 防护失效");
  assert.match(verifySh, /与带外摘要不一致：疑似摘要与产物被同时改写/);
  assert.match(verifySh, /未提供 --expected-checksums-digest/);
  // 严禁脚本自己读同目录 CHECKSUM-ANCHOR.txt 充当带外值（那等于没做）。
  assert.ok(!/expected="\$\(.*CHECKSUM-ANCHOR/.test(verifySh),
    "禁止从产物目录内的文件自动推导带外摘要");
});

test("G10-04 严格模式区分「失败」与「无证据」，不得把 SKIP 报成通过", () => {
  assert.match(verifySh, /exit 1/, "校验失败必须 fail closed");
  assert.match(verifySh, /exit 3/, "严格模式下未验证项必须单独退出码");
  assert.match(verifySh, /UNVERIFIED=\(\)/, "必须维护未验证项集合");
  assert.match(verifySh, /UNVERIFIED\+=\(/, "未验证项必须被收集，不得静默丢弃");
  assert.match(verifySh, /不得声称完整性已验证/);
  assert.match(verifySh, /--allow-missing-tools/,
    "工具缺失必须显式豁免，不能静默跳过");
  assert.match(verifySh, /未要求签名验签；对外分发场景必须启用 --require-signature/);
});

test("G10-05 cosign keyless 签名脚本：无工具时绝不伪造签名", () => {
  assert.match(signSh, /sign-blob --yes --bundle/,
    "Cosign v3+ 的 sign-blob 必须带 --bundle");
  assert.match(signSh, /SHA256SUMS\.bundle\.json/);
  assert.match(signSh, /status=unsigned/);
  assert.match(signSh, /cosign-unavailable/);
  assert.match(signSh, /exit 3/, "无签名证据必须返回独立退出码");
  assert.match(signSh, /--require/);
  assert.match(signSh, /禁止匿名签发/);
  assert.ok(!/--key\b/.test(signSh), "禁止使用 PEM 私钥参数（keyless 优先）");
  assert.ok(!/BEGIN (?:RSA |EC )?PRIVATE KEY/.test(signSh), "禁止内嵌私钥");
});

test("G10-06 验签脚本固定身份、绑定摘要、失败即拒绝", () => {
  assert.match(verifySigSh, /verify-blob/);
  assert.match(verifySigSh, /--bundle/);
  assert.match(verifySigSh, /--certificate-identity "\$IDENTITY"/);
  assert.match(verifySigSh, /--certificate-oidc-issuer "\$ISSUER"/);
  assert.match(verifySigSh, /拒绝验签（禁止从产物目录自证身份）/);
  assert.match(verifySigSh, /不得含通配符/);
  assert.match(verifySigSh, /套用旧 bundle/, "必须校验签名状态摘要与当前清单一致");
  assert.ok(!/certificate-identity-regexp/.test(verifySigSh),
    "禁止通配身份正则（部署安全规范 §4 明令禁止）");
  assert.match(verifySigSh, /禁止部署/);
});

test("G10-07 发布工作流：最小权限、平台 provenance、签名与验签闭环", () => {
  assert.match(releaseYml, /id-token: write/, "缺少 OIDC 权限，keyless 无法签发短时证书");
  assert.match(releaseYml, /attestations: write/, "缺少 attestation 持久化权限");
  assert.match(releaseYml, /sigstore\/cosign-installer@[0-9a-f]{40}\s+#\s*v4\.1\.3/);
  assert.match(releaseYml, /actions\/attest-build-provenance@[0-9a-f]{40}\s+#\s*v3/,
    "provenance 必须由平台 action 签发，不能用 run: 自签");
  assert.match(releaseYml, /sign-artifacts\.sh dist\/secure/);
  assert.match(releaseYml, /verify-signatures\.sh dist\/secure/);
  assert.match(releaseYml, /--require-signature/);
  assert.match(releaseYml, /--expected-checksums-digest/);
  assert.match(releaseYml, /制品仓库之外/);
  assert.ok(!/pull_request_target/.test(releaseYml),
    "禁止带 secrets 的 pull_request_target（流水线卫生要求）");
  // 只解析真实 YAML 顶层 permissions 块，避免文件头注释里的字样造成误判。
  const topPermissions = releaseYml.match(/^permissions:\s*\r?\n((?:[ \t]+.*\r?\n)+)/m);
  assert.ok(topPermissions, "缺少顶层 permissions 块");
  assert.match(topPermissions[1], /contents: read/);
  assert.ok(!/id-token: write/.test(topPermissions[1]), "顶层不得授予 id-token: write");
  assert.ok(!/attestations: write/.test(topPermissions[1]), "顶层不得授予 attestations: write");
});

test("G10-08 带外信任锚真实拦截「摘要与产物被同时改写」（N-06）", async () => {
  const distDir = path.join(root, "dist");
  await mkdir(distDir, { recursive: true });
  const dir = await mkdtemp(path.join(distDir, "g10-"));
  const rel = path.relative(root, dir).split(path.sep).join("/");
  const names = ["aggrelay-api", "aggrelay-migrate", "aggrelay-bootstrap"];

  const writeFixture = async (salt) => {
    const lines = [];
    for (const name of names) {
      const content = Buffer.from(`fixture-${name}-${salt}\n`);
      await writeFile(path.join(dir, name), content);
      lines.push(`${sha256(content)}  ${name}\n`);
    }
    return lines.join("");
  };

  const runVerify = (digest) => spawnSync(
    "bash",
    ["scripts/linux/verify-artifacts.sh", rel, "--strict", "--allow-missing-tools",
      "--expected-checksums-digest", digest],
    { cwd: root, encoding: "utf8" }
  );

  try {
    const original = await writeFixture("clean");
    await writeFile(path.join(dir, "SHA256SUMS"), original);
    await writeFile(path.join(dir, "BUILD-INFO.txt"), "vcs_revision=fixture\n");
    await writeFile(path.join(dir, "SBOM.json"), '{"Path":"example.com/aggrelay"}\n');
    const anchor = sha256(original);

    // 正向：带外摘要与清单一致，信任锚分支必须明确通过。
    // fixture 不是真实 Go 二进制，go version -m 等断言失败属预期，
    // 本用例只验证「带外摘要」这一分支的行为。
    const good = runVerify(anchor);
    assert.ok(!good.error, `无法执行校验脚本: ${good.error}`);
    assert.match(good.stdout, /SHA256SUMS 与带外摘要一致/,
      "正确的带外摘要应被接受");
    assert.ok(!/与带外摘要不一致/.test(good.stdout + good.stderr));

    // 负向：攻击者同时替换三个二进制并重写 SHA256SUMS，使 sha256sum -c 依然通过。
    // 唯一能发现该攻击的证据就是带外记录的旧摘要。
    const tampered = await writeFixture("tampered");
    await writeFile(path.join(dir, "SHA256SUMS"), tampered);
    assert.notEqual(sha256(tampered), anchor, "篡改后清单摘要必须变化");

    const bad = runVerify(anchor);
    assert.ok(!bad.error, `无法执行校验脚本: ${bad.error}`);
    const output = bad.stdout + bad.stderr;
    assert.match(output, /与带外摘要不一致：疑似摘要与产物被同时改写/,
      "带外信任锚必须识别「清单与产物被同时改写」");
    assert.equal(bad.status, 1, "该场景必须 fail closed（退出码 1）");
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test("G10-09 脚本安全底线与全链路接入", () => {
  const all = [buildSh, verifySh, signSh, verifySigSh];
  for (const [index, source] of all.entries()) {
    const name = Object.keys(scripts)[index];
    assert.match(source, /set -euo pipefail/, `${name} 缺少严格模式`);
    assert.ok(!/rm\s+-rf/.test(source), `${name} 禁止自动化递归删除`);
    assert.ok(!/GOSUMDB=off/.test(source), `${name} 禁止关闭模块校验数据库`);
    assert.ok(!/-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----/.test(source),
      `${name} 不得内含私钥`);
  }
  for (const target of ["secure-build", "verify-artifacts", "sign-artifacts", "verify-signatures", "gates"]) {
    assert.match(makefile, new RegExp(`^${target}:`, "m"), `Makefile 缺少 ${target}`);
  }
  assert.match(qualityYml, /supply-chain\.test\.mjs/, "CI 未运行 G10");
  assert.match(gatesDoc, /## G10/, "阶段门禁规范未登记 G10");
  assert.match(gatesDoc, /G1～G\d+ 不是生产上线证明/);
  assert.match(spec, /带外摘要/, "部署安全规范未登记带外信任锚");
});

test("G10-10 构建脚本固定工具链并以版本校验 fail-fast，不静默退回旧版本", () => {
  // 实测教训：仅写 export GOTOOLCHAIN=local，在依赖 auto 切换工具链的机器上
  // 会退回 bootstrap 版本（go.mod 1.27.4 / bootstrap 1.26.0）并在 go mod verify 处失败。
  assert.match(buildSh, /GOTOOLCHAIN="\$\{GOTOOLCHAIN:-local\}"/,
    "发布默认锁定 local，但必须允许显式覆盖并登记");
  assert.match(buildSh, /REQUIRED_GO=/, "必须读取 go.mod 的 go 指令");
  assert.match(buildSh, /env GOVERSION/, "必须读取实际生效的工具链版本");
  assert.match(buildSh, /工具链版本不匹配/, "版本不一致必须 fail-fast");
  assert.match(buildSh, /go_version_actual=/, "BUILD-INFO 必须记录实际工具链版本");
  assert.ok(!/export GOTOOLCHAIN=local\b/.test(buildSh),
    "禁止无条件强制 local 且跳过版本校验");
});

/** 递归收集指定目录下需要扫描的交付文本（排除依赖与构建产物）。 */
async function collectTexts(directory, excludedDirs = []) {
  const entries = await readdir(path.join(root, directory), { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const relative = `${directory}/${entry.name}`;
    if (entry.isDirectory()) {
      if (excludedDirs.includes(entry.name)) continue;
      files.push(...await collectTexts(relative, excludedDirs));
    } else if (/\.(?:md|ya?ml|json|sh|cjs|mjs|js|vue|html|css|conf|service|template|example)$/.test(entry.name)) {
      files.push(relative);
    }
  }
  return files;
}

test("G10-11 母版仓库不得固化真实部署资产，文档统一使用 RFC 5737 / 2606 示例值", async () => {
  // 前序只清理了 web/ 源码，README.md 与《生产部署指南》仍写死真实
  // 公网 IP / 域名；派生平台会连带泄漏上游基础设施信息，必须全仓锁死。
  const forbidden = [
    { pattern: /43\.159\.228\.15/, label: "真实公网 IP" },
    { pattern: /yh-ad\.com/, label: "真实生产域名" },
    { pattern: /qQ0aZorkFaYCfYiNTSiS/, label: "明文管理员口令" }
  ];
  const targets = [
    "README.md",
    ...await collectTexts("docs"),
    ...await collectTexts("configs"),
    ...await collectTexts("scripts"),
    ...await collectTexts("deploy"),
    ...await collectTexts("web", ["node_modules", "dist", "shots"])
  ];
  assert.ok(targets.length >= 50, `扫描覆盖面过小: ${targets.length}`);
  for (const relative of targets) {
    const text = await read(relative);
    for (const { pattern, label } of forbidden) {
      assert.ok(!pattern.test(text), `${relative} 仍固化${label}`);
    }
  }

  const guide = await read("docs/deployment/生产部署指南.md");
  assert.match(guide, /RFC 5737/, "部署指南必须声明 IP 使用 RFC 5737 文档地址段");
  assert.match(guide, /RFC 2606/, "部署指南必须声明域名使用 RFC 2606 保留域");
  assert.match(guide, /203\.0\.113\.10/);
  assert.match(guide, /example\.com/);
  assert.match(guide, /母版仓库\*\*不得固化真实生产资产\*\*/);
  assert.match(await read("README.md"), /母版仓库不固化真实生产 IP/);
});
