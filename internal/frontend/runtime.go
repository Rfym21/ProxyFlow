//go:build !embedweb

package frontend

import "io/fs"

// embedded 在非嵌入构建模式下为 nil，回退到运行目录下的 web/dist。
var embedded fs.FS
