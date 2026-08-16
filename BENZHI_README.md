# task053-jsonpatch

进程内的「JSON 文档补丁服务」。按文档 ID 管理若干 JSON 文档（任意合法 JSON 值：对象、数组、数字、字符串、布尔、null），调用方提交一个有序操作序列（补丁），服务将该补丁**原子地**应用到文档上：要么全部操作成功并提交新文档，要么任一操作失败则文档保持原样不变。支持 `add` / `remove` / `replace` / `move` / `copy` / `test` 六种操作，路径遵循 JSON Pointer（RFC 6900）语法。所有状态保存在进程内存中，不依赖外部服务。

主要输入：通过 HTTP 接收文档创建请求（任意合法 JSON 值）、补丁应用请求（操作数组）。
主要输出：文档 ID 与解析后的文档内容、应用补丁后的新文档、失败时首个失败操作序号与原因。

## 本地命令

```bash
go build ./...          # 编译
go run . --smoke-test   # 执行内置自检后退出（不依赖外部服务）
go run . --addr :8080   # 启动 HTTP 服务
go test ./...           # 运行全部测试
```

## Docker 构建

构建脚本 `build_benzhi_docker.sh` 接受两个参数：镜像名、平台。

```bash
# amd64
bash ./build_benzhi_docker.sh go-task-benzhi:amd64 linux/amd64

# arm64
bash ./build_benzhi_docker.sh go-task-benzhi:arm64 linux/arm64
```

进入容器：

```bash
docker run -it go-task-benzhi:amd64
docker run -it go-task-benzhi:arm64
```
