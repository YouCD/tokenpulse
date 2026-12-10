# Token Pulse — build orchestration
#
#   make web     仅编译前端（Vite → web/dist）
#   make server  仅编译后端（不嵌入前端，无需 web/dist 存在）
#   make embed   编译前端并嵌入后端二进制（默认目标）
#
# 嵌入通过 Go build tag 控制：
#   -tags embed_web  → 内嵌 web/dist（web_embed.go）
#   默认             → 纯后端（web_embed_stub.go）

BINARY  := bin/token-pulse
WEB_DIR := web
PORT    ?= 8081
DATA    ?= ./data

.PHONY: all web server embed run clean help

all: embed

## 仅编译前端：npm install（如需）+ vite build → web/dist
web:
	@cd $(WEB_DIR) && \
	if [ ! -d node_modules ]; then npm install; fi && \
	npm run build

## 仅编译后端：不嵌入前端，web/dist 可以不存在
server:
	@mkdir -p bin
	go build -o $(BINARY) .

## 前端嵌入后端二进制：先编译前端，再带 embed_web tag 编译后端
embed: web
	@mkdir -p bin
	go build -tags embed_web -o $(BINARY) .

## 开发运行：go run 整个 main 包（必须写 "."，写 main.go 会漏掉同包的 web_embed_*.go）
run:
	go run . --port $(PORT) --data $(DATA)

## 清理构建产物
clean:
	rm -rf bin
	rm -rf $(WEB_DIR)/dist

## 显示帮助
help:
	@echo "Targets:"
	@echo "  make web     - build frontend only (vite -> web/dist)"
	@echo "  make server  - build backend only (no embedded frontend)"
	@echo "  make embed   - build frontend and embed it into backend binary (default)"
	@echo "  make run     - dev run without embedding (PORT=8081 DATA=./data)"
	@echo "  make clean   - remove bin/ and web/dist"
	@echo "Binary output: $(BINARY)"

check:
	@cd web&&npm run typecheck
	@cd web&&npm run lint
	@cd web&&npm run lint:fix
	@cd web&&npm run format
	@cd web&&npm run format:check
	@golangci-lint run ./...
	@gofumpt -w .