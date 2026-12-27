.PHONY: web dev build run clean

VERSION ?= 0.1.0
LDFLAGS := -X main.version=$(VERSION)

# 构建前端（产出 web/dist）
web:
	cd web && npm ci && npm run build

# 前端开发模式（热更新，需另开终端跑 go run）
dev-web:
	cd web && npm run dev

# 构建单文件二进制（含前端）
build: web
	go build -ldflags "$(LDFLAGS)" -o bin/webutils ./cmd/webutils

# 本地运行
run:
	go run -ldflags "$(LDFLAGS)" ./cmd/webutils -open

clean:
	rm -rf bin
	find web/dist -mindepth 1 ! -name .gitkeep -delete 2>/dev/null || true
