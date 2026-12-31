package keeper_test

import (
	"context"
	"fmt"
	"testing"

	"cosmossdk.io/core/address"
	sdkmath "cosmossdk.io/math"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	"orchain/testutil/sample"
	"orchain/x/registry/keeper"
	module "orchain/x/registry/module"
	"orchain/x/registry/types"
)

// testUOR 接受测试中的整数或字符串字面量，并保留 sdk.Int 的任意精度语义。
func testUOR(value any) sdk.Coin {
	integer, ok := sdkmath.NewIntFromString(fmt.Sprint(value))
	if !ok {
		panic(fmt.Sprintf("invalid test uor amount %v", value))
	}
	return sdk.NewCoin(amount.BaseDenom, integer)
}

type fixture struct {
	ctx          context.Context
	keeper       keeper.Keeper
	addressCodec address.Codec
	// storeKey 用于测试直接写入底层 KV，模拟真实节点状态损坏时 collections 的解码错误。
	storeKey *storetypes.KVStoreKey
}

func initFixture(t *testing.T) *fixture {
	t.Helper()

	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	// 账户地址统一使用 origins 前缀；
	// Registry 单测也固定该前缀，才能覆盖默认平台执行器地址的权限边界。
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)

	storeService := runtime.NewKVStoreService(storeKey)
	ctx := testutil.DefaultContextWithDB(t, storeKey, storetypes.NewTransientStoreKey("transient_test")).Ctx

	authority := authtypes.NewModuleAddress(types.GovModuleName)

	k := keeper.NewKeeper(
		storeService,
		encCfg.Codec,
		addressCodec,
		authority,
		sample.AdminKeeper{Codec: addressCodec, Address: authority},
	)

	// 初始化模块参数
	if err := k.Params.Set(ctx, types.DefaultParams()); err != nil {
		t.Fatalf("failed to set params: %v", err)
	}
	// 全新链的 InitGenesis 必须显式初始化两个发号序列；
	// 普通 Keeper 单测默认模拟该稳定状态，缺失序列只在状态损坏专项测试中显式构造。
	if err := k.NextAgentID.Set(ctx, 1); err != nil {
		t.Fatalf("failed to initialize next agent id: %v", err)
	}
	if err := k.NextWorkflowID.Set(ctx, 1); err != nil {
		t.Fatalf("failed to initialize next workflow id: %v", err)
	}

	return &fixture{
		ctx:          ctx,
		keeper:       k,
		addressCodec: addressCodec,
		storeKey:     storeKey,
	}
}

func TestNewKeeperRejectsEmptyAuthority(t *testing.T) {
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)

	// Bech32 codec 对空 bytes 的 BytesToString 返回空字符串且不报错；
	// Keeper 构造器保留装配元数据的地址约束；传入有效 Admin 依赖，确保失败原因确实是空 authority。
	require.Panics(t, func() {
		keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, nil, sample.AdminKeeper{Codec: addressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)})
	})
}

func TestNewKeeperRejectsZeroAuthority(t *testing.T) {
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)

	// 20 字节全零可被 Bech32 编码，但不满足模块声明地址约束；有效 Admin 依赖不能掩盖本项检查。
	require.Panics(t, func() {
		keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, make([]byte, 20), sample.AdminKeeper{Codec: addressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)})
	})
}

func TestNewKeeperRejectsNonEVMAuthorityLength(t *testing.T) {
	for _, length := range []int{19, 21} {
		t.Run(fmt.Sprintf("%d bytes", length), func(t *testing.T) {
			encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
			addressCodec := addresscodec.NewBech32Codec("origins")
			storeKey := storetypes.NewKVStoreKey(types.StoreKey)
			storeService := runtime.NewKVStoreService(storeKey)
			authority := make([]byte, length)
			for index := range authority {
				authority[index] = 1
			}

			// Registry 声明的 authority 元数据保持 EVM/Cosmos 统一的 20 字节账户域。
			require.Panics(t, func() {
				keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, authority, sample.AdminKeeper{Codec: addressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)})
			})
		})
	}
}

// testAddress 生成固定的 origins bech32 地址，方便测试 owner / creator 权限。
func testAddress(t *testing.T, seed byte) string {
	t.Helper()
	return testAddressWithLength(t, seed, 20)
}

// formerRunExecutorTestAddress 只在回归测试中重建曾经写死在二进制里的地址。
// 该地址不再具有永久权限；保留字节级 fixture 可以证明删除历史地址判断后它按普通账户处理。
func formerRunExecutorTestAddress(t *testing.T) string {
	t.Helper()
	payload := []byte{
		0x70, 0x99, 0x79, 0x70, 0xc5, 0x18, 0x12, 0xdc, 0x3a, 0x01,
		0x0c, 0x7d, 0x01, 0xb5, 0x0e, 0x0d, 0x17, 0xdc, 0x79, 0xc8,
	}
	bech32Address, err := sdk.Bech32ifyAddressBytes("origins", payload)
	require.NoError(t, err)
	return bech32Address
}

// testAddressWithLength 专门生成 codec 能解码、但未必符合 EVM address(20 bytes) 的 Bech32 地址。
// Registry owner 会作为 EVM caller/payee 身份使用，测试必须区分“Bech32 可解码”和“EVM 可表示”。
func testAddressWithLength(t *testing.T, seed byte, length int) string {
	t.Helper()

	addr := make(sdk.AccAddress, length)
	for i := range addr {
		addr[i] = seed
	}

	bech32, err := sdk.Bech32ifyAddressBytes("origins", addr)
	if err != nil {
		t.Fatalf("failed to build test address seed=%d length=%d: %v", seed, length, err)
	}
	if bech32 == "" {
		t.Fatalf("empty test address for seed=%d length=%d", seed, length)
	}
	return bech32
}

// TestNewKeeperRejectsMissingAdminKeeper 防止生产装配丢失动态权限源后回退到旧 authority，
// 使用合法地址及其他依赖，确保测试只验证缺少 AdminKeeper 的启动拒绝。
func TestNewKeeperRejectsMissingAdminKeeper(t *testing.T) {
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)
	authority := authtypes.NewModuleAddress(types.GovModuleName)
	require.PanicsWithValue(t, "admin keeper cannot be nil", func() {
		keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, authority, nil)
	})
}
