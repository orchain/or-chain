package app

import (
	"errors"
	"os"
	"strings"
	"testing"

	"cosmossdk.io/log/v2"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	evmcommon "github.com/cosmos/evm/precompiles/common"
	"github.com/cosmos/evm/x/vm/statedb"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
)

type atomicFailureMode uint8

const (
	failureNone atomicFailureMode = iota
	failureError
	failurePanic
	failureOutOfGas
	failureEVMRevert
)

func TestCosmosEVMDependencyIncludesNativePrecompileRollback(t *testing.T) {
	// Origins 的业务预编译会在 Cosmos SDK KV 状态写入后继续执行 EVM gas 与 revert 逻辑；
	// 固定到 v0.7.4 是为了同时保留上游对 out-of-gas、原生状态回滚边界和本轮安全公告的修复，
	// 禁止后续依赖整理把 Cosmos EVM 静默降级到缺少这些安全修复的版本。
	goMod, err := os.ReadFile("../go.mod")
	require.NoError(t, err)
	for _, line := range strings.Split(string(goMod), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "github.com/cosmos/evm" {
			require.Equal(t, "v0.7.4", fields[1], "必须固定包含原生预编译回滚与本轮安全补丁的 Cosmos EVM 版本")
			return
		}
	}
	t.Fatal("go.mod 中未找到 github.com/cosmos/evm")
}

func TestCosmosEVMNativePrecompileAtomicRollback(t *testing.T) {
	// Cosmos EVM 的 chain config 是进程级单例；整个表只创建一次真实 App，再为每个场景建立独立 StateDB cache。
	testApp := newAppForORGenesisTest()
	storeKey := testApp.GetKey(registrytypes.StoreKey)
	tests := []struct {
		name          string
		failure       atomicFailureMode
		wantCommitted bool
	}{
		{"native error", failureError, false},
		{"native panic", failurePanic, false},
		{"out of gas", failureOutOfGas, false},
		{"evm revert", failureEVMRevert, false},
		{"success", failureNone, true},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			// 使用真实 Origins App 和生产 EVMKeeper，确保 snapshot 覆盖 Registry、Run、Resource、Bank 等实际装配的 KVStore。
			// 共享 App 没有执行 InitChain；直接从已挂载的 CommitMultiStore 建独立 cache，
			// 既不依赖 BaseApp 的 checkState，也保证每个失败场景不会把 KV 写入其他子测试。
			ctx := sdk.NewContext(testApp.CommitMultiStore().CacheMultiStore(), cmtproto.Header{Height: 1}, true, log.NewNopLogger())
			stateDB := statedb.New(ctx, testApp.EVMKeeper, statedb.NewEmptyTxConfig())
			evm := vm.NewEVM(vm.BlockContext{}, stateDB, params.TestChainConfig, vm.Config{})
			caller := common.HexToAddress("0x1111111111111111111111111111111111111111")
			contractAddress := common.HexToAddress("0x0000000000000000000000000000000000000901")
			const gasLimit uint64 = 1_000_000
			contract := vm.NewContract(caller, contractAddress, uint256.NewInt(0), gasLimit, nil)
			precompile := evmcommon.Precompile{
				KvGasConfig:          storetypes.KVGasConfig(),
				TransientKVGasConfig: storetypes.TransientGasConfig(),
				ContractAddress:      contractAddress,
			}
			key := []byte("atomic-write")
			value := []byte(testCase.name)

			// RunNativeAction 把 SDK 写入放进 StateDB 管理的 CacheMultiStore，并向 EVM journal 注册回滚点。
			// 这里的外层 snapshot/revert 与 go-ethereum 调用帧失败时的动作相同，能真实验证 KV 写入是否随 EVM 失败撤销。
			evmSnapshot := stateDB.Snapshot()
			var runErr error
			var panicValue any
			func() {
				defer func() {
					panicValue = recover()
				}()
				_, runErr = precompile.RunNativeAction(evm, contract, func(actionCtx sdk.Context) ([]byte, error) {
					actionCtx.KVStore(storeKey).Set(key, value)
					switch testCase.failure {
					case failureError:
						return nil, errors.New("模拟原生 handler 失败")
					case failurePanic:
						panic("模拟原生 handler panic")
					case failureOutOfGas:
						// 写入发生后再耗尽 SDK gas，覆盖最容易把半成品状态遗留到 EVM cache 的失败顺序。
						actionCtx.GasMeter().ConsumeGas(gasLimit+1, "模拟原生预编译 out of gas")
					case failureEVMRevert:
						return nil, vm.ErrExecutionReverted
					}
					return []byte("ok"), nil
				})
			}()

			failed := runErr != nil || panicValue != nil
			if failed {
				// EVM 调用帧失败会回到调用前 snapshot；该动作必须同时触发 precompile journal 中的 MultiStore 回滚。
				stateDB.RevertToSnapshot(evmSnapshot)
			}
			cacheCtx, err := stateDB.GetCacheContext()
			require.NoError(t, err)
			require.Equal(t, testCase.wantCommitted, cacheCtx.KVStore(storeKey).Has(key))

			if testCase.failure == failureOutOfGas {
				// 升级后仍须保留 ErrOutOfGas，让 EVM 消耗本调用帧剩余 gas；包装成普通 revert 会改变共识 gas 语义。
				require.ErrorIs(t, runErr, vm.ErrOutOfGas)
				require.NotErrorIs(t, runErr, vm.ErrExecutionReverted)
			}
		})
	}
}
