package registry_test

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
	"orchain/x/registry/keeper"
	registry "orchain/x/registry/module"
	"orchain/x/registry/types"
)

func TestValidateGenesisRejectsNonSignableRegistryOwners(t *testing.T) {
	encodingConfig := moduletestutil.MakeTestEncodingConfig(registry.AppModule{})
	accountCodec := addresscodec.NewBech32Codec("origins")
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	registryKeeper := keeper.NewKeeper(
		runtime.NewKVStoreService(storeKey),
		encodingConfig.Codec,
		accountCodec,
		bytesOfLength(20, 9),
		sample.AdminKeeper{Codec: accountCodec, Address: bytesOfLength(20, 9)},
	)
	appModule := registry.NewAppModule(encodingConfig.Codec, registryKeeper, nil, nil)

	for _, testCase := range []struct {
		name  string
		owner []byte
		want  string
	}{
		{name: "十九字节 owner", owner: bytesOfLength(19, 1), want: "20 bytes"},
		{name: "二十一字节 owner", owner: bytesOfLength(21, 1), want: "20 bytes"},
		{name: "零 owner", owner: make([]byte, 20), want: "zero"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			owner, err := accountCodec.BytesToString(testCase.owner)
			require.NoError(t, err)
			genesis := types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{{
					BillingMode: types.AgentBillingModeFixed,
					AgentId:     1,
					Owner:       owner,
					Name:        "Genesis Agent",
					AgentType:   "text",
					PriceUor:    sdk.NewInt64Coin(amount.BaseDenom, 1),
					Status:      types.RegistryStatusActive,
				}},
				NextAgentId:    2,
				NextWorkflowId: 1,
			}
			rawGenesis := encodingConfig.Codec.MustMarshalJSON(&genesis)

			// `originsd genesis validate` 调用模块 ValidateGenesis，而不是 Keeper.InitGenesis；
			// 因此不可签名 owner 必须在节点写入任何状态之前就被部署预检拒绝。
			err = appModule.ValidateGenesis(encodingConfig.Codec, encodingConfig.TxConfig, rawGenesis)

			require.ErrorContains(t, err, testCase.want)
			require.True(t, types.ErrInvalidRequest.Is(err), "坏 Registry owner 应返回模块 invalid request: %v", err)
		})
	}
}

func TestRegistryConsensusVersionIncludesExtendedLengthMigration(t *testing.T) {
	// v3 新增三个持久化 Params 字段；版本必须递增，升级管理器才会执行 v2→v3 回填迁移。
	// v4 在 v3 存储上增加动态 Admin 权限和长度收紧兼容保护。
	require.Equal(t, uint64(4), registry.AppModule{}.ConsensusVersion())
}

// bytesOfLength 构造指定长度的非零账户 payload，专门覆盖 Bech32 合法但不属于 20 字节 EVM 账户域的输入。
func bytesOfLength(length int, value byte) []byte {
	result := make([]byte, length)
	for index := range result {
		result[index] = value
	}
	return result
}
