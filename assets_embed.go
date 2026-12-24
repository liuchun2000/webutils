// Package assets 内嵌前端构建产物 web/dist。
// 构建顺序：先 `make web`（npm run build 产出 web/dist），
// 再 `go build`；dist 缺失时用占位 index.html 也能编译。
// 本包位于模块根目录，因此 import 路径为 "github.com/liuchun2000/webutils"。
package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:web/dist
var dist embed.FS

// DistFS 返回以 web/dist 为根的文件系统（可直接交给 http.FileServerFS）。
func DistFS() fs.FS {
	sub, err := fs.Sub(dist, "web/dist")
	if err != nil {
		panic("assets: web/dist missing: " + err.Error())
	}
	return sub
}
