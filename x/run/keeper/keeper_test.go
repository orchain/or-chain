package keeper_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"cosmossdk.io/core/address"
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
	registrytypes "orchain/x/registry/types"
	"orchain/x/run/keeper"
	module "orchain/x/run/module"
	"orchain/x/run/types"
)

type fixture struct {
	ctx          context.Context
	keeper       keeper.Keeper
	addressCodec address.Codec
	registry     *testRegistryKeeper
	bank         *testBankKeeper
	// storeKey 用于测试直接写入底层 KV，模拟 Run 主表存在坏字节时的读取行为。
	storeKey *storetypes.KVStoreKey
}

const (
	testInputHash  = "0x1111111111111111111111111111111111111111111111111111111111111111"
	testResultHash = "0x2222222222222222222222222222222222222222222222222222222222222222"
)

type testRegistryKeeper struct {
	agents    map[uint64]registrytypes.Agent
	workflows map[uint64]registrytypes.Workflow
}

func newTestRegistryKeeper() *testRegistryKeeper {
	return &testRegistryKeeper{agents: map[uint64]registrytypes.Agent{}, workflows: map[uint64]registrytypes.Workflow{}}
}

func (k *testRegistryKeeper) GetAgent(_ context.Context, agentID uint64) (registrytypes.Agent, error) {
	agent, ok := k.agents[agentID]
	if !ok {
		return registrytypes.Agent{}, registrytypes.ErrAgentNotFound
	}
	return agent, nil
}

func (k *testRegistryKeeper) GetWorkflow(_ context.Context, workflowID uint64) (registrytypes.Workflow, error) {
	workflow, ok := k.workflows[workflowID]
	if !ok {
		return registrytypes.Workflow{}, registrytypes.ErrWorkflowNotFound
	}
	return workflow, nil
}

// testBankKeeper 用独立账户余额模拟 x/bank；新计费路径直接从授权 owner 发送给 Run.payee。
type testBankKeeper struct {
	balances       map[string]sdk.Coins
	accountSendErr error
	sendCalls      int
}

func newTestBankKeeper() *testBankKeeper {
	return &testBankKeeper{balances: map[string]sdk.Coins{}}
}

func bankKey(address sdk.AccAddress) string { return string(address) }

func (k *testBankKeeper) SpendableCoins(_ context.Context, address sdk.AccAddress) sdk.Coins {
	return k.balances[bankKey(address)]
}

func (k *testBankKeeper) SendCoins(_ context.Context, sender sdk.AccAddress, recipient sdk.AccAddress, coins sdk.Coins) error {
	k.sendCalls++
	if k.accountSendErr != nil {
		return k.accountSendErr
	}
	if !k.balances[bankKey(sender)].IsAllGTE(coins) {
		return types.ErrInsufficientBalance
	}
	k.balances[bankKey(sender)] = k.balances[bankKey(sender)].Sub(coins...)
	k.balances[bankKey(recipient)] = k.balances[bankKey(recipient)].Add(coins...)
	return nil
}

func initFixture(t *testing.T) *fixture {
	t.Helper()
	return initFixtureWithDependencies(t, newTestRegistryKeeper(), newTestBankKeeper())
}

func TestNewKeeperRejectsZeroAuthority(t *testing.T) {
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)

	// 20 字节全零可以被 Bech32 codec 编码，但没有可用私钥；若作为 authority，
	// Run Params 将永久无法通过治理消息更新，因此构造 Keeper 时必须 fail-fast。
	require.Panics(t, func() {
		keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, make([]byte, 20), newTestRegistryKeeper(), newTestBankKeeper(), sample.AdminKeeper{Codec: addressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)})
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

			// Bech32 codec 接受变长 payload，但 Run 的治理 authority 与 EVM/Cosmos 账户域必须统一为精确 20 字节。
			require.Panics(t, func() {
				keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, authority, newTestRegistryKeeper(), newTestBankKeeper(), sample.AdminKeeper{Codec: addressCodec, Address: authtypes.NewModuleAddress(types.GovModuleName)})
			})
		})
	}
}

func initFixtureWithDependencies(t *testing.T, registryKeeper types.RegistryKeeper, bankKeeper types.BankKeeper) *fixture {
	t.Helper()
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModule{})
	addressCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	storeService := runtime.NewKVStoreService(storeKey)
	ctx := testutil.DefaultContextWithDB(t, storeKey, storetypes.NewTransientStoreKey("transient_test")).Ctx
	// 测试上下文使用有效的 Unix 时间和正区块高度，确保 Run 时间/高度不变量与真实链环境一致。
	ctx = sdk.UnwrapSDKContext(ctx).WithBlockTime(time.Unix(100, 0)).WithBlockHeight(10)
	authority := authtypes.NewModuleAddress(types.GovModuleName)
	k := keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, authority, registryKeeper, bankKeeper, sample.AdminKeeper{Codec: addressCodec, Address: authority})
	params := testRunParams(t)
	if err := k.Params.Set(ctx, params); err != nil {
		t.Fatalf("failed to set params: %v", err)
	}
	// 真实新链由 InitGenesis 初始化发号序列；测试夹具也显式建立相同不变量，
	// 只有专门的旧状态回填测试才移除该 Item。
	if err := k.NextRunID.Set(ctx, 1); err != nil {
		t.Fatalf("failed to set next run id: %v", err)
	}
	if err := k.NextAuthorizationID.Set(ctx, 1); err != nil {
		t.Fatalf("failed to set next authorization id: %v", err)
	}
	registryFixture, _ := registryKeeper.(*testRegistryKeeper)
	bankFixture, _ := bankKeeper.(*testBankKeeper)
	return &fixture{ctx: ctx, keeper: k, addressCodec: addressCodec, registry: registryFixture, bank: bankFixture, storeKey: storeKey}
}

func testAddress(t *testing.T, seed byte) string {
	t.Helper()
	addr := make(sdk.AccAddress, 20)
	for i := range addr {
		addr[i] = seed
	}
	bech32, err := sdk.Bech32ifyAddressBytes("origins", addr)
	if err != nil {
		t.Fatalf("failed to build test address %d: %v", seed, err)
	}
	return bech32
}

// testRunOperator 是所有 Run Keeper 测试显式注入的当前执行器，避免测试夹具依赖生产默认地址。
func testRunOperator(t *testing.T) string {
	t.Helper()
	return testAddress(t, 0x7a)
}

// testRunParams 返回已经完成部署注入且能通过严格校验的 Run 参数。
func testRunParams(t *testing.T) types.Params {
	t.Helper()
	params := types.DefaultParams()
	params.DefaultRunOperator = testRunOperator(t)
	return params
}

func testUOR(value int64) sdk.Coin { return sdk.NewInt64Coin(amount.BaseDenom, value) }

func setTestBalance(t *testing.T, f *fixture, owner string, value int64) {
	t.Helper()
	addressBz, err := f.addressCodec.StringToBytes(owner)
	if err != nil {
		t.Fatalf("invalid test owner: %v", err)
	}
	f.bank.balances[bankKey(sdk.AccAddress(addressBz))] = sdk.NewCoins(testUOR(value))
}

func testBalance(t *testing.T, f *fixture, owner string) sdk.Coin {
	t.Helper()
	addressBz, err := f.addressCodec.StringToBytes(owner)
	if err != nil {
		t.Fatalf("invalid test owner: %v", err)
	}
	return sdk.NewCoin(amount.BaseDenom, f.bank.SpendableCoins(f.ctx, sdk.AccAddress(addressBz)).AmountOf(amount.BaseDenom))
}

func validFixedAgent(t *testing.T, agentID uint64, ownerSeed byte, priceUOR int64, status string) registrytypes.Agent {
	t.Helper()
	return registrytypes.Agent{
		AgentId: agentID, Owner: testAddress(t, ownerSeed), Name: "Test Agent", AgentType: "text",
		PriceUor: testUOR(priceUOR), Status: status, BillingMode: registrytypes.AgentBillingModeFixed,
		BaseUor: testUOR(0), InputTokenRateUor: testUOR(0), OutputTokenRateUor: testUOR(0),
	}
}

func validTokenAgent(t *testing.T, agentID uint64, ownerSeed byte) registrytypes.Agent {
	t.Helper()
	agent := validFixedAgent(t, agentID, ownerSeed, 0, registrytypes.RegistryStatusActive)
	agent.BillingMode = registrytypes.AgentBillingModeToken
	agent.BaseUor = testUOR(1)
	agent.InputTokenRateUor = testUOR(1)
	agent.OutputTokenRateUor = testUOR(2)
	agent.TokenRateUnit = 1000
	return agent
}

func validWorkflow(t *testing.T, workflowID uint64, ownerSeed byte, priceUOR int64, stepCount uint32, status string) registrytypes.Workflow {
	t.Helper()
	return registrytypes.Workflow{
		WorkflowId: workflowID, Owner: testAddress(t, ownerSeed), Name: "Test Workflow",
		PriceUor: testUOR(priceUOR), StepCount: stepCount, Status: status,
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
		keeper.NewKeeper(storeService, encCfg.Codec, addressCodec, authority, newTestRegistryKeeper(), newTestBankKeeper(), nil)
	})
}
