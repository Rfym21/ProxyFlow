// Package frontend 提供管理前端的静态资源访问。
//
// 默认使用运行目录下的 web/dist；通过 build tag `embedweb` 构建时
// （构建脚本会先把 /web 的产物复制到 internal/frontend/dist），
// 静态资源会被编译进二进制，便于单文件部署与 Docker 镜像使用。
// 两种方式都不可用时前端页面不启用，仅提供 API 接口。
package frontend

import (
	"io/fs"
	"os"
	"path"
)

// FS 返回前端静态资源文件系统。
//
// 返回值：
//   - fs.FS: 可供 http.FS 使用的静态资源文件系统
func FS() fs.FS {
	if embedded != nil {
		return embedded
	}
	return os.DirFS("web/dist")
}

// Available 判断是否存在可用的前端构建产物。
//
// 返回值：
//   - bool: index.html 存在时返回 true
func Available() bool {
	info, err := fs.Stat(FS(), "index.html")
	return err == nil && !info.IsDir()
}

// Exists 判断指定路径的静态文件是否存在。
//
// 参数：
//   - name: 以 / 开头的 URL 路径
//
// 返回值：
//   - bool: 存在且为普通文件时返回 true
func Exists(name string) bool {
	clean := path.Clean("/" + name)
	if clean == "/" {
		return false
	}
	info, err := fs.Stat(FS(), clean[1:])
	return err == nil && !info.IsDir()
}

// ReadFile 读取静态文件内容。
//
// 参数：
//   - name: 相对文件系统的文件路径
//
// 返回值：
//   - []byte: 文件内容
//   - error: 读取错误
func ReadFile(name string) ([]byte, error) {
	return fs.ReadFile(FS(), name)
}
