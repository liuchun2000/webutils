.PHONY: web dev build run clean

# 构建前端（产出 web/dist）
web:
	cd web && npm install && npm run build

# 前端开发模式（热更新，需另开终端跑 go run）
dev-web:
	cd web && npm run dev

# 构建单文件二进制（含前端）
build: web
	go build -o bin/webutils ./cmd/webutils

# 本地运行
run:
	go run ./cmd/webutils -open

clean:
	rm -rf bin web/dist
