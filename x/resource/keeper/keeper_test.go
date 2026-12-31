package keeper_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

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
	"orchain/x/resource/keeper"
	module "orchain/x/resource/module"
	"orchain/x/resource/types"
)

// testUOR 用 sdk.Int 构造任意精度 uor，覆盖 18 位精度租赁价格而不经过 int64。
func testUOR(value any) sdk.Coin {
	integer, ok := sdkmath.NewIntFromString(fmt.Sprint(value))
	if !ok {
		panic(fmt.Sprintf("invalid test uor amount %v", value))
	}
	return sdk.NewCoin(amount.BaseDenom, integer)
}

// validV4LeaseRecord 构造带完整套餐与托管快照的 v4 测试租约。
// 查询、Genesis 和生命周期测试必须使用真实协议可产生的记录，不能再依赖已删除的任意时间窗旧租约。
func validV4LeaseRecord(
	leaseID uint64,
	resourceID uint64,
	lessee string,
	payee string,
	operator string,
	status string,
) types.LeaseRecord {
	unitPrice := testUOR("1")
	lease := types.LeaseRecord{
		LeaseId:            leaseID,
		ResourceId:         resourceID,
		Lessee:             lessee,
		Status:             status,
		Operator:           operator,
		CreatedAt:          100,
		UpdatedAt:          100,
		Payee:              payee,
		BillingPeriod:      types.BillingPeriodMonth,
		PeriodCount:        1,
		UnitPriceUor:       unitPrice,
		TotalPriceUor:      unitPrice,
		PaidOutUor:         amount.ZeroUORCoin(),
		RefundedUor:        amount.ZeroUORCoin(),
		TermSeconds:        types.MonthTermSeconds,
		ActivationDeadline: 100 + int64(types.DefaultActivationTimeoutSeconds),
	}
	if status != types.LeaseStatusCreated {
		lease.StartAt = 100
		lease.EndAt = 100 + types.MonthTermSeconds
		// active/expired 都必然已经经过激活原子付款，静态测试夹具必须同步体现全额 paid_out。
		lease.PaidOutUor = unitPrice
	}
	return lease
}

type fixture struct {
	ctx          context.Context
	keeper       keeper.Keeper
	addressCodec address.Codec
	bankKeeper   *testBankKeeper
	// storeKey 用于测试直接写入底层 KV，覆盖 collections 解码失败这类状态损坏场景。
	storeKey *storetypes.KVStoreKey
}

type testBankKeeper struct {
	// spendable 模拟普通账户可花 OR 余额，用于验证租户扣款以及 owner 收款、lessee 退款。
	spendable map[string]sdk.Coins
	// moduleBalances 按模块名模拟模块账户余额，使测试能区分“已进入托管”与“已支付给 owner”。
	moduleBalances map[string]sdk.Coins
	// accountToModuleErr 允许用例在 Bank 写入前注入失败，验证失败交易不会创建 Lease 或增加负债。
	accountToModuleErr error
	// moduleToAccountErr 允许退款或领取在资金移动前失败，验证 Lease 与负债不会提前落账。
	moduleToAccountErr error
}

func newTestBankKeeper() *testBankKeeper {
	return &testBankKeeper{
		spendable:      map[string]sdk.Coins{},
		moduleBalances: map[string]sdk.Coins{},
	}
}

func (b *testBankKeeper) SpendableCoins(_ context.Context, addr sdk.AccAddress) sdk.Coins {
	return b.spendable[addr.String()]
}

func (b *testBankKeeper) GetBalance(_ context.Context, addr sdk.AccAddress, denom string) sdk.Coin {
	if addr.Equals(authtypes.NewModuleAddress(types.ModuleName)) {
		return sdk.NewCoin(denom, b.moduleBalances[types.ModuleName].AmountOf(denom))
	}
	return sdk.NewCoin(denom, b.spendable[addr.String()].AmountOf(denom))
}

func (b *testBankKeeper) SendCoinsFromAccountToModule(
	_ context.Context,
	from sdk.AccAddress,
	recipientModule string,
	coins sdk.Coins,
) error {
	if b.accountToModuleErr != nil {
		return b.accountToModuleErr
	}
	fromKey := from.String()
	if !b.spendable[fromKey].IsAllGTE(coins) {
		return types.ErrInvalidRequest.Wrap("test bank insufficient account funds")
	}
	remaining, negative := b.spendable[fromKey].SafeSub(coins...)
	if negative {
		return types.ErrInvalidRequest.Wrap("test bank negative account funds")
	}
	b.spendable[fromKey] = remaining
	b.moduleBalances[recipientModule] = b.moduleBalances[recipientModule].Add(coins...)
	return nil
}

func (b *testBankKeeper) SendCoinsFromModuleToAccount(
	_ context.Context,
	senderModule string,
	to sdk.AccAddress,
	coins sdk.Coins,
) error {
	if b.moduleToAccountErr != nil {
		return b.moduleToAccountErr
	}
	if !b.moduleBalances[senderModule].IsAllGTE(coins) {
		return types.ErrEscrowUnderfunded.Wrap("test bank insufficient module funds")
	}
	remaining, negative := b.moduleBalances[senderModule].SafeSub(coins...)
	if negative {
		return types.ErrEscrowUnderfunded.Wrap("test bank negative module funds")
	}
	b.moduleBalances[senderModule] = remaining
	b.spendable[to.String()] = b.spendable[to.String()].Add(coins...)
	return nil
}

// SendCoins 暂时模拟旧版 CreateLease 的账户直达转账。
// 托管入口切换完成后测试将不再调用此方法，并会与生产 BankKeeper 接口一起删除。
func (b *testBankKeeper) SendCoins(_ context.Context, from sdk.AccAddress, to sdk.AccAddress, coins sdk.Coins) error {
	fromKey := from.String()
	if !b.spendable[fromKey].IsAllGTE(coins) {
		return types.ErrInvalidRequest.Wrap("test bank insufficient funds")
	}
	remaining, negative := b.spendable[fromKey].SafeSub(coins...)
	if negative {
		return types.ErrInvalidRequest.Wrap("test bank negative funds")
	}
	b.spendable[fromKey] = remaining
	b.spendable[to.String()] = b.spendable[to.String()].Add(coins...)
	return nil
}

func (b *testBankKeeper) setSpendable(addressCodec address.Codec, t *testing.T, bech32 string, coins sdk.Coins) {
	t.Helper()
	addrBytes, err := addressCodec.StringToBytes(bech32)
	if err != nil {
		t.Fatalf("failed to decode address %s: %v", bech32, err)
	}
	b.spendable[sdk.AccAddress(addrBytes).String()] = coins
}

func (b *testBankKeeper) balanceFor(addressCodec address.Codec, t *testing.T, bech32 string) sdk.Coins {
	t.Helper()
	addrBytes, err := addressCodec.StringToBytes(bech32)
	if err != nil {
		t.Fatalf("failed to decode address %s: %v", bech32, err)
	}
	return b.spendable[sdk.AccAddress(addrBytes).String()]
}

// moduleBalanceFor 返回指定模块账户的模拟余额，供托管、释放和退款测试断言资金守恒。
func (b *testBankKeeper) moduleBalanceFor(moduleName string) sdk.Coins {
	return b.moduleBalances[moduleName]
}

func initFixture(t *testing.T) *fixture {
	t.Helper()

	return initFixtureWithBankKeeper(t, newTestBankKeeper())
}

func initFixtureWithBankKeeper(t *testing.T, bankKeeper types.BankKeeper) *fixture {
	t.Helper()

	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)

	storeService := runtime.NewKVStoreService(storeKey)
	ctx := testutil.DefaultContextWithDB(t, storeKey, storetypes.NewTransientStoreKey("transient_test")).Ctx
	// 测试夹具使用固定的共识时间，避免 SDK 默认上下文随墙钟变化，
	// 否则使用 100/3700 等确定性时间戳的租赁用例会随着真实日期推移而误判为已过期。
	ctx = sdk.UnwrapSDKContext(ctx).WithBlockTime(time.Unix(0, 0))

	authority := authtypes.NewModuleAddress(types.GovModuleName)

	k := keeper.NewKeeper(
		storeService,
		encCfg.Codec,
		addressCodec,
		authority,
		bankKeeper,
		sample.AdminKeeper{Codec: addressCodec, Address: authority},
	)

	// 测试模拟初始化命令已经把部署方显式提供的 Resource Operator 写入 Genesis。
	params := testResourceParams(t)
	if err := k.Params.Set(ctx, params); err != nil {
		t.Fatalf("failed to set params: %v", err)
	}
	// 新链 Genesis 会把 Resource 与 Lease 的发号序列都初始化为 1；
	// 测试夹具默认复现正常链状态，缺失序列必须由专项测试显式删除。
	if err := k.NextResourceID.Set(ctx, 1); err != nil {
		t.Fatalf("failed to initialize next resource id: %v", err)
	}
	if err := k.NextLeaseID.Set(ctx, 1); err != nil {
		t.Fatalf("failed to initialize next lease id: %v", err)
	}
	// 正常新链会在 InitGenesis 完成主表写入后把生命周期派生索引标记为 ready；
	// keeper 单元测试默认模拟该稳定状态，只有迁移专项测试才显式切换为 false 并绕过 SetLeaseRecord 注入 v1 数据。
	if err := k.LeaseLifecycleIndexReady.Set(ctx, true); err != nil {
		t.Fatalf("failed to mark lease lifecycle indexes ready: %v", err)
	}

	testBank, _ := bankKeeper.(*testBankKeeper)
	return &fixture{
		ctx:          ctx,
		keeper:       k,
		addressCodec: addressCodec,
		bankKeeper:   testBank,
		storeKey:     storeKey,
	}
}

func TestNewKeeperRejectsEmptyAuthority(t *testing.T) {
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)

	// Cosmos Bech32 codec 可把空 bytes 编码为空字符串且不报错；治理 authority 为空必须在节点构造期立即 panic。
	require.Panics(t, func() {
		keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, nil, newTestBankKeeper(), sample.AdminKeeper{Codec: addressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)})
	})
}

func TestNewKeeperRejectsZeroAuthority(t *testing.T) {
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)

	// 20 字节全零 authority 可编码为合法 Bech32，却没有任何可用私钥；
	// 该值不满足保留的模块装配地址约束；测试同时提供有效 Admin 依赖，避免因缺少依赖而假通过。
	require.Panics(t, func() {
		keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, make([]byte, 20), newTestBankKeeper(), sample.AdminKeeper{Codec: addressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)})
	})
}

func TestNewKeeperRejectsNonEVMResourceAuthorityLengths(t *testing.T) {
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)

	for _, length := range []int{19, 21} {
		t.Run(fmt.Sprintf("%d bytes", length), func(t *testing.T) {
			// Bech32 codec 会接受 19/21 字节并生成合法文本，但 Resource authority 最终映射到 EVM msg.sender，必须精确为 20 字节。
			require.Panics(t, func() {
				keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, bytes.Repeat([]byte{1}, length), newTestBankKeeper(), sample.AdminKeeper{Codec: addressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)})
			})
		})
	}
}

// testAddressWithLength 生成指定字节长度的 origins Bech32 地址。
// Bech32 codec 只验证编码和前缀，并不会保证账户能无损映射到 EVM address；
// 因此测试需要显式构造 19/21 字节地址，覆盖“文本合法但 EVM 长度非法”的安全边界。
func testAddressWithLength(t *testing.T, seed byte, length int) string {
	t.Helper()

	addr := make(sdk.AccAddress, length)
	for i := range addr {
		addr[i] = seed
	}

	bech32, err := sdk.Bech32ifyAddressBytes("origins", addr)
	if err != nil {
		t.Fatalf("failed to build test address %d: %v", seed, err)
	}
	return bech32
}

// testAddress 生成固定的 20 字节 origins/EVM 兼容地址，方便测试 owner、lessee 和 operator 权限。
func testAddress(t *testing.T, seed byte) string {
	t.Helper()

	return testAddressWithLength(t, seed, 20)
}

// testResourceOperator 是 Resource Keeper 测试显式配置的当前执行器。
func testResourceOperator(t *testing.T) string {
	t.Helper()
	return testAddress(t, 0x7b)
}

// testResourceParams 返回模拟部署脚本已注入 Operator 的完整 Resource 参数。
func testResourceParams(t *testing.T) types.Params {
	t.Helper()
	params := types.DefaultParams()
	params.DefaultResourceOperator = testResourceOperator(t)
	return params
}

// validResourceListing 构造可以被租赁入口正常消费的完整 ResourceListing。
// CreateLease 会读取 ResourceListing 作为扣款和容量判断依据；
// 测试夹具必须包含 name/region/spec_summary 等读侧必需字段，避免省略字段伪装成真实链状态损坏。
func validResourceListing(t *testing.T, resourceID uint64, ownerSeed byte, capacitySlots uint32, status string) types.ResourceListing {
	t.Helper()

	return types.ResourceListing{
		ResourceId: resourceID,
		Owner:      testAddress(t, ownerSeed),
		// 测试资源默认让 owner 同时收款；需要验证独立财务钱包的测试会显式覆盖该字段。
		PayoutAddress:   testAddress(t, ownerSeed),
		Name:            "A100 Node",
		Region:          "us-east",
		SpecSummary:     "A100 80G x 1",
		MonthlyPriceUor: testUOR("2000000000000000000"),
		YearlyPriceUor:  testUOR("20000000000000000000"),
		Status:          status,
		CapacitySlots:   capacitySlots,
	}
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
		keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, authority, newTestBankKeeper(), nil)
	})
}
