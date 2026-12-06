// 这个目录是 Vue 前端，不是 Go 包。
//
// 放置嵌套 go.mod 的唯一目的：让根模块执行 `go build ./...` / `go test ./...`
// 时跳过 web/ 子树，不遍历 web/node_modules（数万个第三方文件、符号链接与
// npm 安装期间的临时断链）。Go 的 ./... 模式会忽略嵌套模块目录。
//
// 请勿在此目录内添加 Go 源码；后端代码统一放在 internal/ 与 cmd/。
module aggrelay/web-frontend

go 1.27.4
