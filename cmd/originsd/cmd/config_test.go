package cmd

import (
	"bytes"
	"reflect"
	"testing"
	"text/template"
	"time"

	cmtcfg "github.com/cometbft/cometbft/config"
	cosmosevmconfig "github.com/cosmos/evm/server/config"
	"github.com/stretchr/testify/require"
)

func TestInitCometBFTConfigUsesBoundedProductionDefaults(t *testing.T) {
	cfg := initCometBFTConfig()
	upstreamDefaults := cmtcfg.DefaultConfig()
	// Krakatoa 必须采用 app 模式，避免生成的节点在第一次启动时拒绝配置。
	require.Equal(t, "app", cfg.Mempool.Type)

	// 256 MiB 可以容纳正常交易高峰，同时避免上游 1 GiB 默认值让单节点
	// 在垃圾交易持续灌入时占用过多内存；这里只收紧容量，不改变单笔交易大小。
	require.EqualValues(t, 256*1024*1024, cfg.Mempool.MaxTxsBytes)

	// 500ms 只替换成功提交后的固定等待；提案、prevote 和 precommit 超时继续沿用
	// CometBFT 默认值，让网络抖动或验证者缺席时仍有足够恢复时间。skip=false 保证空块也不会无等待自旋。
	require.Equal(t, 500*time.Millisecond, cfg.Consensus.TimeoutCommit)
	require.False(t, cfg.Consensus.SkipTimeoutCommit)
	require.Equal(t, upstreamDefaults.Consensus.TimeoutPropose, cfg.Consensus.TimeoutPropose)
	require.Equal(t, upstreamDefaults.Consensus.TimeoutPrevote, cfg.Consensus.TimeoutPrevote)
	require.Equal(t, upstreamDefaults.Consensus.TimeoutPrecommit, cfg.Consensus.TimeoutPrecommit)
}

func TestInitAppConfigUsesOriginsEVMDefaults(t *testing.T) {
	configTemplate, configValue := initAppConfig()
	require.NotEmpty(t, configTemplate)
	evmConfig, ok := configValue.(cosmosevmconfig.Config)
	require.True(t, ok)

	// 500ms 出块时每 10000 个区块约 5000 秒生成一个状态快照，保持原 5 秒出块、
	// 每 1000 块的墙钟频率；只保留最近 2 份限制磁盘占用，500 个连接给 JSON-RPC 提供明确上限。
	require.EqualValues(t, 10000, evmConfig.StateSync.SnapshotInterval)
	require.EqualValues(t, 2, evmConfig.StateSync.SnapshotKeepRecent)
	require.False(t, evmConfig.JSONRPC.AllowInsecureUnlock)
	require.Equal(t, 500, evmConfig.JSONRPC.MaxOpenConnections)

	rendered, err := renderConfigTemplate(configTemplate, configValue)
	require.NoError(t, err)

	// 开发链固定最低 gas 价格和 EVM chainId。
	// 这里直接渲染 app.toml 模板，确保新初始化节点不会写入 Cosmos EVM 上游示例默认值。
	require.Contains(t, rendered, `minimum-gas-prices = "1000000000uor"`)
	require.Contains(t, rendered, "evm-chain-id = 786002")
}

func renderConfigTemplate(configTemplate string, configValue any) (string, error) {
	// initAppConfig 当前返回结构体指针；测试中解引用后再渲染，避免模板读取字段时受指针层级影响。
	value := reflect.ValueOf(configValue)
	if value.Kind() == reflect.Pointer {
		configValue = value.Elem().Interface()
	}

	tmpl, err := template.New("app-config").Parse(configTemplate)
	if err != nil {
		return "", err
	}

	var buffer bytes.Buffer
	if err := tmpl.Execute(&buffer, configValue); err != nil {
		return "", err
	}

	return buffer.String(), nil
}
