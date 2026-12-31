package app

import (
	"errors"

	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/client"
	evmmempool "github.com/cosmos/evm/mempool"
)

// evmMempool 只替换官方交易池的新块订阅生命周期，交易校验、排序、广播与重检仍使用官方实现。
type evmMempool struct {
	*evmmempool.Mempool
	listener evmBlockListener
}

// SetEventBus 使用可恢复的订阅器，不能再调用官方未处理 Canceled 的同名方法。
func (m *evmMempool) SetEventBus(bus *cmttypes.EventBus) {
	m.listener.SetEventBus(bus)
}

// HasEventBus 查询实际监听生命周期，避免嵌入的官方对象仍报告其未使用的 eventBus 字段。
func (m *evmMempool) HasEventBus() bool {
	m.listener.mu.Lock()
	defer m.listener.mu.Unlock()
	if m.listener.done == nil {
		return false
	}
	select {
	case <-m.listener.done:
		return false
	default:
		return true
	}
}

// Close 先等待所有状态刷新结束，再关闭官方交易池，防止后台读取已关闭的资源。
func (m *evmMempool) Close() error {
	m.listener.Close()
	return m.Mempool.Close()
}

// RegisterTxService 同时提供官方交易广播客户端；上游启动器只识别原始具体交易池类型，
// 应用层包装后必须在该客户端已经连接本地 CometBFT 的服务注册阶段显式设置。
func (app *App) RegisterTxService(ctx client.Context) {
	app.EVMMempool.SetClientCtx(ctx)
	app.App.RegisterTxService(ctx)
}

// Close 在数据库关闭前停止交易池及订阅；两类清理即使各自失败也都会执行。
func (app *App) Close() error {
	poolErr := app.EVMMempool.Close()
	return errors.Join(poolErr, app.App.Close())
}
