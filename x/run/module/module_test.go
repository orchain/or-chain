package run_test

import (
	"testing"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	"github.com/stretchr/testify/require"

	"orchain/internal/amount"
	"orchain/testutil/sample"
	registrytypes "orchain/x/registry/types"
	"orchain/x/run/keeper"
	run "orchain/x/run/module"
	"orchain/x/run/types"
)

func TestValidateGenesisRejectsNonSignableRunActors(t *testing.T) {
	encodingConfig := moduletestutil.MakeTestEncodingConfig(run.AppModule{})
	accountCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	runKeeper := keeper.NewKeeper(
		runtime.NewKVStoreService(storeKey),
		encodingConfig.Codec,
		accountCodec,
		bytesOfLength(20, 9),
		nil,
		nil,
		sample.AdminKeeper{Codec: accountCodec, Address: bytesOfLength(20, 9)},
	)
	appModule := run.NewAppModule(encodingConfig.Codec, runKeeper, nil)

	for _, testCase := range []struct {
		name   string
		actor  []byte
		mutate func(*types.Run, string)
		want   string
	}{
		{name: "十九字节 creator", actor: bytesOfLength(19, 1), mutate: func(record *types.Run, actor string) { record.Creator = actor }, want: "20 bytes"},
		{name: "二十一字节 payee", actor: bytesOfLength(21, 2), mutate: func(record *types.Run, actor string) { record.Payee = actor }, want: "20 bytes"},
		{name: "零 creator", actor: make([]byte, 20), mutate: func(record *types.Run, actor string) { record.Creator = actor }, want: "zero"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			invalidActor, err := accountCodec.BytesToString(testCase.actor)
			require.NoError(t, err)
			creator, err := accountCodec.BytesToString(bytesOfLength(20, 1))
			require.NoError(t, err)
			payee, err := accountCodec.BytesToString(bytesOfLength(20, 2))
			require.NoError(t, err)
			genesis := validRunGenesis(creator, payee)
			testCase.mutate(&genesis.Runs[0], invalidActor)
			rawGenesis := encodingConfig.Codec.MustMarshalJSON(&genesis)

			// 部署命令只调用 AppModule.ValidateGenesis；Run 的纯 types 校验已经维护 20 字节非零 actor 规则，
			// 本测试锁定该部署预检边界，避免未来把地址检查只留在 InitGenesis 而产生“预检通过、启动失败”的回归。
			err = appModule.ValidateGenesis(encodingConfig.Codec, encodingConfig.TxConfig, rawGenesis)

			require.ErrorContains(t, err, testCase.want)
		})
	}
}

func validRunGenesis(creator string, payee string) types.GenesisState {
	params := types.DefaultParams()
	// DefaultParams 现在只表示“不含部署环境地址的模板”，其空 Operator 不能通过 Genesis 校验。
	// 模块级地址边界测试必须显式注入一个合法 Operator，才能确保断言命中 creator/payee 的目标规则。
	params.DefaultRunOperator = creator
	return types.GenesisState{
		Params: params,
		Authorizations: []types.RunSpendAuthorization{{
			AuthorizationId: 1,
			Owner:           creator,
			SpendLimitUor:   sdk.NewInt64Coin(amount.BaseDenom, 100),
			SpentUor:        amount.ZeroUORCoin(),
			CreatedAt:       90,
			UpdatedAt:       100,
			ExpiresAt:       1_000,
		}},
		CurrentAuthorizations: []types.CurrentRunAuthorization{{
			Owner: creator, AuthorizationId: 1,
		}},
		Runs: []types.Run{{
			RunId: 1, AuthorizationId: 1, Creator: creator, Payee: payee, RunType: types.RunTypeAgent, TargetId: 1,
			InputHash: "input-hash", InputUri: "ipfs://input", PriceUor: sdk.NewInt64Coin(amount.BaseDenom, 10),
			ChargedUor: amount.ZeroUORCoin(),
			Status:     types.RunStatusPending, BillingMode: registrytypes.AgentBillingModeFixed, BaseUor: amount.ZeroUORCoin(),
			InputTokenRateUor: amount.ZeroUORCoin(), OutputTokenRateUor: amount.ZeroUORCoin(), CreatedAt: 100, UpdatedAt: 100, CreatedHeight: 42, ExpiresAt: 18_100,
		}},
		NextRunId:           2,
		NextAuthorizationId: 2,
	}
}

// bytesOfLength 构造指定长度的非零账户 payload，覆盖“Bech32 可编码但不是 EVM 账户”的边界输入。
func bytesOfLength(length int, value byte) []byte {
	result := make([]byte, length)
	for index := range result {
		result[index] = value
	}
	return result
}
