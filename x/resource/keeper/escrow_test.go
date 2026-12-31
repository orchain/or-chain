package keeper

import (
	"bytes"
	"context"
	"testing"

	"github.com/cosmos/cosmos-sdk/codec"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	"orchain/testutil/sample"
	"orchain/x/resource/types"
)

// escrowBankKeeper 只模拟聚合负债测试需要的 Resource 模块余额；
// 其余 Bank 方法保留完整接口签名，若测试意外触发资金移动会立即 panic。
type escrowBankKeeper struct {
	resourceBalance sdk.Coin
}

func (b *escrowBankKeeper) SpendableCoins(context.Context, sdk.AccAddress) sdk.Coins {
	panic("unexpected SpendableCoins call in escrow liability test")
}

func (b *escrowBankKeeper) GetBalance(_ context.Context, address sdk.AccAddress, denom string) sdk.Coin {
	resourceAddress := authtypes.NewModuleAddress(types.ModuleName)
	if !address.Equals(resourceAddress) || denom != amount.BaseDenom {
		return sdk.NewInt64Coin(denom, 0)
	}
	return b.resourceBalance
}

func (b *escrowBankKeeper) SendCoinsFromAccountToModule(context.Context, sdk.AccAddress, string, sdk.Coins) error {
	panic("unexpected account-to-module transfer in escrow liability test")
}

func (b *escrowBankKeeper) SendCoinsFromModuleToAccount(context.Context, string, sdk.AccAddress, sdk.Coins) error {
	panic("unexpected module-to-account transfer in escrow liability test")
}

func (b *escrowBankKeeper) SendCoins(context.Context, sdk.AccAddress, sdk.AccAddress, sdk.Coins) error {
	panic("unexpected legacy transfer in escrow liability test")
}

// newEscrowTestKeeper 创建只包含真实 Collections 存储和最小 Bank 依赖的 Keeper。
func newEscrowTestKeeper(t *testing.T, bankKeeper *escrowBankKeeper) (Keeper, context.Context) {
	t.Helper()

	interfaceRegistry := codectypes.NewInterfaceRegistry()
	cdc := codec.NewProtoCodec(interfaceRegistry)
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)
	ctx := testutil.DefaultContextWithDB(t, storeKey, storetypes.NewTransientStoreKey("escrow_transient_test")).Ctx

	return NewKeeper(
		storeService,
		cdc,
		addresscodec.NewBech32Codec("origins"),
		bytes.Repeat([]byte{1}, 20),
		bankKeeper,
		sample.AdminKeeper{Codec: addresscodec.NewBech32Codec("origins"), Address: bytes.Repeat([]byte{1}, 20)},
	), ctx
}

func TestEscrowLiabilityAddsSubtractsAndRejectsInvalidState(t *testing.T) {
	bankKeeper := &escrowBankKeeper{resourceBalance: sdk.NewInt64Coin(amount.BaseDenom, 100)}
	k, ctx := newEscrowTestKeeper(t, bankKeeper)

	// 全新 Genesis 初始化前缺失负债键只允许按 0uor 起算，首次增加必须得到规范 Coin。
	require.NoError(t, k.addEscrowLiability(ctx, sdk.NewInt64Coin(amount.BaseDenom, 100)))
	liability, err := k.EscrowLiabilityUor.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, sdk.NewInt64Coin(amount.BaseDenom, 100), liability)

	require.NoError(t, k.subtractEscrowLiability(ctx, sdk.NewInt64Coin(amount.BaseDenom, 30)))
	liability, err = k.EscrowLiabilityUor.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, sdk.NewInt64Coin(amount.BaseDenom, 70), liability)

	err = k.subtractEscrowLiability(ctx, sdk.NewInt64Coin(amount.BaseDenom, 71))
	require.ErrorContains(t, err, "negative")
	liability, getErr := k.EscrowLiabilityUor.Get(ctx)
	require.NoError(t, getErr)
	require.Equal(t, sdk.NewInt64Coin(amount.BaseDenom, 70), liability)

	err = k.addEscrowLiability(ctx, sdk.NewInt64Coin("uatom", 1))
	require.ErrorContains(t, err, amount.BaseDenom)
}

func TestEscrowLiabilityRequiresModuleBalanceCoverage(t *testing.T) {
	bankKeeper := &escrowBankKeeper{resourceBalance: sdk.NewInt64Coin(amount.BaseDenom, 69)}
	k, ctx := newEscrowTestKeeper(t, bankKeeper)
	require.NoError(t, k.EscrowLiabilityUor.Set(ctx, sdk.NewInt64Coin(amount.BaseDenom, 70)))

	err := k.assertEscrowCovered(ctx)
	require.Error(t, err)
	require.True(t, types.ErrEscrowUnderfunded.Is(err))

	bankKeeper.resourceBalance = sdk.NewInt64Coin(amount.BaseDenom, 70)
	require.NoError(t, k.assertEscrowCovered(ctx))
}
