//go:build embedweb

package frontend

import (
	"embed"
	"io/fs"
)

// distFS 嵌入构建时由构建脚本先把 web/dist 复制到 internal/frontend/dist。
// 目录中始终保留一个占位文件，确保未构建前端时也能通过编译。
//
//go:embed all:dist
var distFS embed.FS

// embedded 指向嵌入的前端构建产物根目录。
var embedded fs.FS = mustSub()

// mustSub 返回嵌入文件系统中 dist 子目录的视图。
func mustSub() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
