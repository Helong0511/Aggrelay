GO ?= go
SECURE_OUT ?= dist/secure

# 带外信任锚：必须从制品仓库之外（Release 说明 / 审计日志 / 工单）取值，
# 禁止从产物目录内的 CHECKSUM-ANCHOR.txt 自动推导，否则 N-06 防护失效。
EXPECTED_DIGEST ?=
# keyless 验签身份：由部署方带外固定，禁止通配符或 .* 正则。
IDENTITY ?=
ISSUER ?= https://token.actions.githubusercontent.com

.PHONY: fmt vet test race build run migrate verify-deps secure-build verify-artifacts sign-artifacts verify-signatures gates

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

build:
	$(GO) build ./...

run:
	$(GO) run ./cmd/aggrelay-api -config configs/aggrelay-api.yaml

migrate:
	$(GO) run ./cmd/aggrelay-migrate -config configs/aggrelay-api.yaml

# 供应链完整性：离线校验本地模块缓存未被改动（不联网、不改文件）。
verify-deps:
	$(GO) mod verify
	$(GO) list -json -m all > /dev/null

# 可复现加固编译 + SHA256SUMS + BUILD-INFO + SBOM + 带外摘要。
# GARBLE=1 时追加混淆（需预先安装 garble，且必须与目标 Go 版本兼容）。
secure-build: verify-deps
	bash scripts/linux/secure-build.sh $(SECURE_OUT)

# 部署前完整性与加固校验（只读，失败即非零退出）。
# 不传 EXPECTED_DIGEST 时严格模式会以退出码 3 拒绝判定通过（fail closed）。
verify-artifacts:
	bash scripts/linux/verify-artifacts.sh $(SECURE_OUT) --strict \
		$(if $(EXPECTED_DIGEST),--expected-checksums-digest $(EXPECTED_DIGEST),)

# Sigstore keyless 签名：对 SHA256SUMS 本身签发，产出 bundle 与签名状态。
# 需要 cosign 与 OIDC 环境；无 cosign 时脚本如实记录 status=unsigned，不伪造证据。
sign-artifacts:
	bash scripts/linux/sign-artifacts.sh $(SECURE_OUT) \
		--identity "$(IDENTITY)" --issuer "$(ISSUER)" --require

# 部署前验签：身份必须由带外提供，验证失败即拒绝部署。
verify-signatures:
	bash scripts/linux/verify-signatures.sh $(SECURE_OUT) \
		--identity "$(IDENTITY)" --issuer "$(ISSUER)" --require

# 全部静态门禁（G1～G18）与静态契约测试。
# 引号交给 Node 自身展开 glob，避免 PowerShell/cmd 下通配符不展开导致 Windows 与 Ubuntu 行为不一致。
gates:
	node --test "tests/gates/*.test.mjs" "tests/*.test.mjs" "tests/web/*.test.mjs"
