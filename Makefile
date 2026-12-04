GO ?= go
TOOLS_DIR ?= $(CURDIR)/.tools/bin
GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint

# 每个含 go.mod 的目录都是独立模块（含 errorx/internal/gormcontract 这类
# 多层嵌套模块）；用 find 递归发现，避免通配符的目录深度上限。
MODULE_DIRS := $(sort $(patsubst %/go.mod,%,$(shell find . -name go.mod -not -path './.git/*' -not -path './.cache/*' -not -path './.tools/*')))

.PHONY: tools lint vuln test check

# 用当前 Go 工具链重建静态检查/漏洞扫描二进制（必须使用与本仓库 Go 版本匹配的 Go 构建）。
tools:
	@mkdir -p $(TOOLS_DIR)
	GOBIN=$(TOOLS_DIR) $(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
	GOBIN=$(TOOLS_DIR) $(GO) install golang.org/x/vuln/cmd/govulncheck@v1.10.0
	@echo "tools installed in $(TOOLS_DIR)"

# go.work 引用的模块缺失时 GOWORK=off 让每个模块独立解析依赖。
lint:
	@set -e; for m in $(MODULE_DIRS); do \
		echo "== golangci-lint $$m"; \
		( cd $$m && GOWORK=off GOLANGCI_LINT_CACHE=$(GOLANGCI_LINT_CACHE) $(TOOLS_DIR)/golangci-lint run ./... ); \
	done

vuln:
	@set -e; for m in $(MODULE_DIRS); do \
		echo "== govulncheck $$m"; \
		( cd $$m && GOWORK=off $(TOOLS_DIR)/govulncheck ./... ); \
	done

test:
	@set -e; for m in $(MODULE_DIRS); do \
		echo "== go test $$m"; \
		( cd $$m && GOWORK=off $(GO) test -race -count=1 ./... ); \
	done

# check 先安装 .tools/bin 中的固定版本工具：全新 clone 直接 make check
# 不应因缺少 golangci-lint/govulncheck 而失败。
check: tools lint vuln test
