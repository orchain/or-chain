package app

import (
	"sync/atomic"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"
)

// newMempoolEventBus 为每个回归用例启动真实事件总线，避免用 mock 掩盖溢出取消语义。
func newMempoolEventBus(t *testing.T) *cmttypes.EventBus {
	t.Helper()
	bus := cmttypes.NewEventBus()
	require.NoError(t, bus.Start())
	t.Cleanup(func() { require.NoError(t, bus.Stop()) })
	return bus
}

// TestEVMMempoolEventsRecoverAfterOverflow 验证慢刷新触发取消后，新块仍能持续更新余额快照。
// 删除取消处理或恢复后的主动刷新会使此用例无法追赶最新状态。
func TestEVMMempoolEventsRecoverAfterOverflow(t *testing.T) {
	bus := newMempoolEventBus(t)
	var chainHeight, observedHeight atomic.Int64
	var blockNext atomic.Bool
	entered, release := make(chan struct{}, 1), make(chan struct{})
	listener := &evmBlockListener{logger: log.NewNopLogger(), notify: func() {
		height := chainHeight.Load()
		if blockNext.CompareAndSwap(true, false) {
			entered <- struct{}{}
			<-release
		}
		observedHeight.Store(height)
	}}
	t.Cleanup(listener.Close)
	listener.SetEventBus(bus)
	chainHeight.Store(1)
	require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	require.Eventually(t, func() bool { return observedHeight.Load() == 1 }, time.Second, time.Millisecond)

	// 控制一次状态读取变慢，随后发布超过内部订阅容量的新块，确定性触发订阅取消。
	blockNext.Store(true)
	require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("没有进入受控的慢刷新")
	}
	chainHeight.Store(42)
	for range 8 {
		require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	}
	close(release)
	require.Eventually(t, func() bool { return observedHeight.Load() == 42 }, time.Second, time.Millisecond,
		"恢复订阅后必须主动追赶停顿期间的最新状态")

	// 恢复后的后续新区块必须继续生效，单次消费旧缓冲事件不能被误判为已经修复。
	chainHeight.Store(43)
	require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	require.Eventually(t, func() bool { return observedHeight.Load() == 43 }, time.Second, time.Millisecond,
		"订阅溢出后不得永久停止刷新")
}

// TestEVMMempoolEventsRebindAndClose 验证重绑会先退出旧监听，关闭后不再访问链状态。
func TestEVMMempoolEventsRebindAndClose(t *testing.T) {
	first, second := newMempoolEventBus(t), newMempoolEventBus(t)
	var calls atomic.Int64
	listener := &evmBlockListener{logger: log.NewNopLogger(), notify: func() { calls.Add(1) }}
	t.Cleanup(listener.Close)
	listener.SetEventBus(first)
	oldDone := listener.done
	listener.SetEventBus(second)
	select {
	case <-oldDone:
	default:
		t.Fatal("重绑返回前旧监听必须退出")
	}
	require.Zero(t, first.NumClientSubscriptions("evm"))
	listener.Close()
	count := calls.Load()
	require.Zero(t, second.NumClientSubscriptions("evm"))
	require.NoError(t, first.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	require.NoError(t, second.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	require.Never(t, func() bool { return calls.Load() != count }, 30*time.Millisecond, time.Millisecond)
	// 应用关闭后不允许重新启动后台监听，避免数据库已关闭时再次读取状态。
	listener.SetEventBus(first)
	require.Zero(t, first.NumClientSubscriptions("evm"))
}

// TestEVMMempoolEventsExitWhenBusStops 验证事件总线关闭后监听会退出，而不是等待永不关闭的 Out。
func TestEVMMempoolEventsExitWhenBusStops(t *testing.T) {
	bus := cmttypes.NewEventBus()
	require.NoError(t, bus.Start())
	listener := &evmBlockListener{logger: log.NewNopLogger(), notify: func() {}}
	t.Cleanup(listener.Close)
	listener.SetEventBus(bus)
	require.NoError(t, bus.Stop())
	select {
	case <-listener.done:
	case <-time.After(time.Second):
		t.Fatal("总线停止后监听没有退出")
	}
}
