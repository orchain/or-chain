package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"cosmossdk.io/log/v2"
	"github.com/cometbft/cometbft/libs/pubsub"
	cmttypes "github.com/cometbft/cometbft/types"
)

// evmBlockListener 串行管理新区块订阅，避免重复绑定与关闭时留下后台状态读取。
type evmBlockListener struct {
	mu     sync.Mutex
	logger log.Logger
	notify func()
	stop   context.CancelFunc
	done   chan struct{}
	closed bool
}

// SetEventBus 绑定新区块来源；重绑前先停止旧监听，确保同一时刻只有一个刷新者。
func (l *evmBlockListener) SetEventBus(bus *cmttypes.EventBus) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.stopLocked()
	ctx, cancel := context.WithCancel(context.Background())
	sub, err := bus.Subscribe(ctx, "evm", cmttypes.EventQueryNewBlockHeader)
	if err != nil {
		cancel()
		panic(err)
	}
	l.stop, l.done = cancel, make(chan struct{})
	done := l.done
	go func() {
		defer close(done)
		defer func() {
			if err := bus.Unsubscribe(context.Background(), "evm", cmttypes.EventQueryNewBlockHeader); err != nil && !errors.Is(err, pubsub.ErrSubscriptionNotFound) {
				l.logger.Error("failed to remove EVM block subscription", "error", err)
			}
		}()
		// 订阅安装与首个事件之间也可能已经提交新区块，先主动读取一次最新状态。
		l.notify()
		for {
			select {
			case <-ctx.Done():
				return
			case <-bus.Quit():
				return
			case <-sub.Out():
				l.notify()
			case <-sub.Canceled():
				if ctx.Err() != nil || !bus.IsRunning() {
					return
				}
				l.logger.Error("EVM block subscription canceled; restoring latest state", "error", sub.Err())
				for {
					// CometBFT 溢出后仍保留客户端订阅登记；必须先清理，直接 Subscribe 会返回 already subscribed。
					if err := bus.Unsubscribe(ctx, "evm", cmttypes.EventQueryNewBlockHeader); err != nil && !errors.Is(err, pubsub.ErrSubscriptionNotFound) {
						l.logger.Error("failed to clear canceled EVM block subscription", "error", err)
					}
					if ctx.Err() != nil || !bus.IsRunning() {
						return
					}
					sub, err = bus.Subscribe(ctx, "evm", cmttypes.EventQueryNewBlockHeader)
					if err == nil {
						// 先订阅再追赶状态，覆盖断线期间的入账与 nonce 变化，后续新区块仍由同一协程串行刷新。
						l.notify()
						l.logger.Info("EVM block subscription restored")
						break
					}
					l.logger.Error("failed to restore EVM block subscription", "error", err)
					select {
					case <-ctx.Done():
						return
					case <-bus.Quit():
						return
					case <-time.After(time.Second):
					}
				}
			}
		}
	}()
}

// stopLocked 等待旧回调全部退出，调用方必须持有生命周期锁。
func (l *evmBlockListener) stopLocked() {
	if l.stop != nil {
		l.stop()
		<-l.done
		l.stop = nil
	}
}

// Close 幂等停止订阅，返回后可以安全关闭交易池与应用数据库。
func (l *evmBlockListener) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	l.stopLocked()
}
