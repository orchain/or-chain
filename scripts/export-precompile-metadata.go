//go:build ignore

// export-precompile-metadata 离线输出当前链的预编译接口，钱包与索引器可直接读取生成的 JSON。
// 例如：go run ./scripts/export-precompile-metadata.go > docs/integration/precompiles.json。
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"orchain/internal/precompilemeta"
)

func main() {
	// ABI 与地址复用链源码唯一事实源，不维护第二套手写定义，也不连接或修改任何链。
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(precompilemeta.Metadata()); err != nil {
		fmt.Fprintln(os.Stderr, "导出预编译元数据失败:", err)
		os.Exit(1)
	}
}
