# Regex Matches

一个轻量 Go Web 调试工具，用来让多条正则规则同时匹配同一段文本，并展示：

- 哪些规则匹配成功
- 每条规则的匹配次数
- 每次匹配的完整文本和位置
- 命名捕获字段，例如 `(?P<user>\w+)`
- 前瞻表达式，例如 `^(?!.*交易详情)`
- 普通捕获分组，例如 `$1`、`$2`
- 正则编译错误
- 保存和读取当前工作区

## 运行

```bash
GOCACHE="$(pwd)/.gocache" go run .
```

打开：

```text
http://localhost:18473
```

## API

```bash
curl -X POST http://localhost:18473/api/match \
  -H 'Content-Type: application/json' \
  -d '{
    "input": "user=alice id=42",
    "rules": [
      {
        "name": "User",
        "pattern": "user=(?P<user>\\w+) id=(?P<id>\\d+)",
        "flags": "m"
      }
    ]
  }'
```

支持的 flags：`i`、`m`、`s`。`g` 可以填写，但服务端始终返回全部匹配。

## 保存文件

页面打开时会自动读取保存文件；当前输入文本或规则发生变化后，会自动延迟保存到：

```text
regexmatches-workspace.json
```

右上角的“保存”和“读取”按钮仍然可以手动触发同样的操作。
