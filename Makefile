BRANCH := $(shell git rev-parse --abbrev-ref HEAD)
COMMIT := $(shell git log -1 --format='%H')
APPNAME := origins

# Cosmos EVM 依赖 go-ethereum 的 secp256k1 CGO 实现；本项目默认启用 CGO，
# 避免本地构建时出现 RecoverPubkey / VerifySignature 未定义的问题。
# 构建、测试和检查共用固定 RPC 补丁，避免普通 make 发布重新带回上游缺陷。
GO_ENV := CGO_ENABLED=1 python3 scripts/evm-rpc-go.py

# 不覆盖用户显式传入的 VERSION。
ifeq (,$(VERSION))
  VERSION := $(shell git describe --exact-match 2>/dev/null)
  # 如果 VERSION 为空，则用分支名和原始 commit hash 组成版本号。
  ifeq (,$(VERSION))
    VERSION := $(BRANCH)-$(COMMIT)
  endif
endif

# 用应用名、客户端名和服务端名更新 ldflags。
ldflags = -X github.com/cosmos/cosmos-sdk/version.Name=$(APPNAME) \
	-X github.com/cosmos/cosmos-sdk/version.AppName=$(APPNAME)d \
	-X github.com/cosmos/cosmos-sdk/version.Version=$(VERSION) \
	-X github.com/cosmos/cosmos-sdk/version.Commit=$(COMMIT)

BUILD_FLAGS := -ldflags '$(ldflags)'
OPENAPI_TMP_DIR := .tmp/openapi

##############
###  测试  ###
##############

test-unit:
	@echo Running unit tests...
	@$(GO_ENV) go test -mod=readonly -v -timeout 30m ./...

test-race:
	@echo Running unit tests with race condition reporting...
	@$(GO_ENV) go test -mod=readonly -v -race -timeout 30m ./...

test-cover:
	@echo Running unit tests and creating coverage report...
	@$(GO_ENV) go test -mod=readonly -v -timeout 30m -coverprofile=$(COVER_FILE) -covermode=atomic ./...
	@go tool cover -html=$(COVER_FILE) -o $(COVER_HTML_FILE)
	@rm $(COVER_FILE)

bench:
	@echo Running unit tests with benchmarking...
	@$(GO_ENV) go test -mod=readonly -v -timeout 30m -bench=. ./...

# test 只保留编译、静态检查和单元测试，保证日常开发能稳定复跑；
# 依赖漏洞审计单独执行 govulncheck，避免上游依赖风险报告阻断本地功能验收。
test: govet test-unit

.PHONY: test test-unit test-race test-cover bench

#################
###  安装  ###
#################

all: install

build:
	@echo "--> building $(APPNAME)d"
	@mkdir -p build
	@$(GO_ENV) go build $(BUILD_FLAGS) -mod=readonly -o build/$(APPNAME)d ./cmd/$(APPNAME)d

install:
	@echo "--> ensure dependencies have not been modified"
	@go mod verify
	@echo "--> installing $(APPNAME)d"
	@$(GO_ENV) go install $(BUILD_FLAGS) -mod=readonly ./cmd/$(APPNAME)d

# 仓库存在 build 目录，因此 build 必须声明为 phony；否则 make 会把目录当成已完成目标并跳过真实 originsd 编译。
.PHONY: all build install

##################
###  Protobuf 生成  ###
##################

# 如果不想使用 Ignite 生成 proto 文件，可以使用该 target。

proto-deps:
	@echo "Installing proto deps"
	@echo "Proto deps present, run 'go tool' to see them"

proto-gen:
	@echo "Generating protobuf files..."
	@ignite generate proto-go --yes
	@$(MAKE) proto-swagger

proto-swagger:
	@echo "Generating OpenAPI swagger files..."
	@rm -rf $(OPENAPI_TMP_DIR)
	@go tool github.com/bufbuild/buf/cmd/buf generate --template proto/buf.gen.swagger.yaml --output $(OPENAPI_TMP_DIR)
	@go run ./scripts/merge_openapi.go $(OPENAPI_TMP_DIR) docs/static/openapi.json

.PHONY: proto-gen proto-swagger

#################
###  代码检查  ###
#################

lint:
	@echo "--> Running linter"
	@$(GO_ENV) go tool github.com/golangci/golangci-lint/cmd/golangci-lint run ./... --timeout 15m

lint-fix:
	@echo "--> Running linter and fixing issues"
	@$(GO_ENV) go tool github.com/golangci/golangci-lint/cmd/golangci-lint run ./... --fix --timeout 15m

###################
### 开发工具 ###
###################

govet:
	@echo Running go vet...
	@$(GO_ENV) go vet ./...

# Cosmos SDK / Cosmos EVM 依赖图很大，默认 symbol 扫描在普通开发机上容易触发 OOM；
# package 扫描用于日常验收先发现依赖风险，具体可达性再对关键包做串行 symbol 复核。
govulncheck:
	@echo Running govulncheck...
	@$(GO_ENV) go tool golang.org/x/vuln/cmd/govulncheck -scan=package ./...

# 可达漏洞门禁只接受 security policy 中精确、未过期的编号，并同时禁止项目直接导入已知高风险包。
verify-vulnerabilities:
	@bash scripts/verify-vulnerability-policy.sh

.PHONY: govet govulncheck verify-vulnerabilities
