package app

import (
	"context"
	"math/big"
	"sync/atomic"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	evmmempool "github.com/cosmos/evm/mempool"
	"github.com/cosmos/evm/mempool/mocks"
	"github.com/cosmos/evm/mempool/txpool/legacypool"
	"github.com/cosmos/evm/x/vm/statedb"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
)

// TestEVMMempoolAcceptsFundedTransactionAfterOverflow 使用真实签名与官方交易池完整入池路径，
// 验证订阅中断期间账户入账后无需重启、手动刷新或重新签名即可提交原交易。
func TestEVMMempoolAcceptsFundedTransactionAfterOverflow(t *testing.T) {
	app := newAppForORGenesisTest()
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	sender := crypto.PubkeyToAddress(key.PublicKey)
	var balance atomic.Uint64
	keeper := mocks.NewVMKeeperI(t)
	fees := mocks.NewFeeMarketKeeper(t)
	// 只替换链上账户读取；签名恢复、余额缓存、费用校验、事件订阅和交易池均为实际实现。
	keeper.On("GetAccount", mock.Anything, mock.Anything).Return(func(_ sdk.Context, addr common.Address) *statedb.Account {
		if addr == sender {
			return &statedb.Account{Balance: uint256.NewInt(balance.Load())}
		}
		return nil
	}).Maybe()
	keeper.On("GetBaseFee", mock.Anything).Return(big.NewInt(100_000_000)).Maybe()
	keeper.On("GetParams", mock.Anything).Return(evmtypes.DefaultParams()).Maybe()
	keeper.On("GetEvmCoinInfo", mock.Anything).Return(OriginsEVMCoinInfo()).Maybe()
	keeper.On("GetCodeHash", mock.Anything, mock.Anything).Return(common.Hash{}).Maybe()
	keeper.On("KVStoreKeys").Return(map[string]storetypes.StoreKey{}).Maybe()
	fees.On("GetBlockGasWanted", mock.Anything).Return(uint64(0)).Maybe()
	queryContext := func(_ int64, _ bool) (sdk.Context, error) {
		ctx := testutil.DefaultContext(storetypes.NewKVStoreKey("mempool-test"), storetypes.NewTransientStoreKey("transient-test"))
		// 全零 root 在官方 StateAt 中表示尚未初始化，必须使用真实区块形态的非零 AppHash。
		return ctx.WithBlockHeader(cmtproto.Header{Height: 1, AppHash: []byte("00000000000000000000000000000000")}).WithBlockTime(time.Now()), nil
	}
	encoder := evmmempool.NewTxEncoder(app.TxConfig())
	ante := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return ctx, nil }
	legacyConfig := legacypool.DefaultConfig
	legacyConfig.Journal = ""
	raw := evmmempool.NewMempool(queryContext, log.NewNopLogger(), keeper, fees, app.TxConfig(),
		evmmempool.NewTxRechecker(ante, encoder), evmmempool.NewTxRechecker(ante, encoder),
		&evmmempool.Config{LegacyPoolConfig: &legacyConfig, BlockGasLimit: 50_000_000, InsertQueueSize: 10}, 100)
	pool := &evmMempool{Mempool: raw, listener: evmBlockListener{logger: log.NewNopLogger(), notify: raw.NotifyNewBlock}}
	t.Cleanup(func() {
		require.NoError(t, pool.Close())
		require.False(t, pool.HasEventBus(), "关闭后不得继续报告活动订阅")
	})
	bus := newMempoolEventBus(t)
	readyHeads := make(chan core.ChainHeadEvent, 1)
	ready := raw.GetBlockchain().SubscribeChainHeadEvent(readyHeads)
	pool.SetEventBus(bus)
	require.True(t, pool.HasEventBus(), "包装后仍须正确报告已经绑定新块订阅")
	// 空测试链的交易池在首个链头前没有 StateDB；等待真实订阅器完成首次刷新后才接收交易。
	select {
	case <-readyHeads:
	case <-time.After(time.Second):
		t.Fatal("初始交易池状态没有就绪")
	}
	ready.Unsubscribe()
	require.NoError(t, raw.GetTxPool().Sync())

	to := common.HexToAddress("0x1111111111111111111111111111111111111111")
	signer := gethtypes.LatestSignerForChainID(big.NewInt(786002))
	signed, err := gethtypes.SignNewTx(key, signer, &gethtypes.LegacyTx{
		To: &to, Value: big.NewInt(1_000_000_000_000_000), Gas: 21_000, GasPrice: big.NewInt(1_000_000_000),
	})
	require.NoError(t, err)
	msg := &evmtypes.MsgEthereumTx{}
	require.NoError(t, msg.FromSignedEthereumTx(signed, signer))
	tx, err := msg.BuildTx(app.TxConfig().NewTxBuilder(), amount.BaseDenom)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.ErrorContains(t, pool.Insert(ctx, tx), "balance 0")

	// 额外的链头消费者模拟一次慢刷新；先确认正在处理，再确定性填满订阅缓冲区。
	slowHeads := make(chan core.ChainHeadEvent)
	slow := raw.GetBlockchain().SubscribeChainHeadEvent(slowHeads)
	t.Cleanup(slow.Unsubscribe)
	observed := make(chan core.ChainHeadEvent, 32)
	observer := raw.GetBlockchain().SubscribeChainHeadEvent(observed)
	defer observer.Unsubscribe()
	require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	select {
	case <-observed:
	case <-ctx.Done():
		t.Fatal("未进入慢刷新")
	}
	for range 8 {
		require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	}
	slow.Unsubscribe()
	// 等待取消前缓冲事件处理完，再执行入账，避免旧缓冲事件碰巧刷新余额而掩盖失联。
	select {
	case <-observed:
	case <-ctx.Done():
		t.Fatal("未处理完旧缓冲事件")
	}
	require.NoError(t, raw.GetTxPool().Sync())
	require.ErrorContains(t, pool.Insert(ctx, tx), "balance 0")
	balance.Store(1_000_000_000_000_000_000)
	require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{}))
	require.Eventually(t, func() bool { return pool.Insert(ctx, tx) == nil }, time.Second, time.Millisecond,
		"账户入账后同一笔签名交易必须通过自动恢复的订阅入池，不能依赖手动 NotifyNewBlock")
}
