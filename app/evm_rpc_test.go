package app

import (
	"encoding/json"
	"math/big"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	"cosmossdk.io/math"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	web3 "github.com/cosmos/evm/rpc/namespaces/ethereum/web3"
	"github.com/cosmos/evm/x/vm/statedb"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/tracing"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/eth/tracers"
	_ "github.com/ethereum/go-ethereum/eth/tracers/native" // 注册真实 callTracer，不用测试替身生成结果。
	gethrpc "github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/require"
)

// TestWeb3Sha3HashesDecodedBytes 捕获把 hex 文本直接求哈希的缺陷，同时验证生产 RPC 参数解码拒绝非法数据。
// 期望值是独立 Keccak 标准向量，不能使用被测 RPC 或相同编码步骤计算期望。
func TestWeb3Sha3HashesDecodedBytes(t *testing.T) {
	server := gethrpc.NewServer()
	require.NoError(t, server.RegisterName("web3", web3.NewPublicAPI()))
	defer server.Stop()
	tests := []struct {
		input string
		want  string
	}{
		{"0x", "0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470"},
		{"0x6e756d6265722829", "0x8381f58a023328485d7a0ec2da42839972077aa88952ab325a467cbe88c1f73e"},
		{"0x62616c616e63654f66286164647265737329", "0x70a08231b98ef4ca268c9cc3f6b4590e4bfec28280db06bb5d45e689f2a360be"},
		{"xyz", ""}, {"0x0", ""}, {"0xzz", ""},
	}
	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			body := `{"jsonrpc":"2.0","id":1,"method":"web3_sha3","params":["` + test.input + `"]}`
			request := httptest.NewRequest("POST", "/", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			server.ServeHTTP(response, request)
			var value struct {
				Result string              `json:"result"`
				Error  *struct{ Code int } `json:"error"`
			}
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &value))
			if test.want == "" {
				require.NotNil(t, value.Error, "非法或奇数长度的 hex 必须在 RPC 边界拒绝")
				require.Equal(t, -32602, value.Error.Code)
				return
			}
			require.Nil(t, value.Error)
			require.Equal(t, test.want, value.Result)
		})
	}
}

// TestEVMTraceRetainsGasForExecutionFailures 直接执行生产 Keeper 和 geth callTracer；
// STOP、REVERT、INVALID 都属于已执行交易，OnTxEnd 必须得到回执耗气，回滚原因仍由调用帧保留。
func TestEVMTraceRetainsGasForExecutionFailures(t *testing.T) {
	testApp := newAppForORGenesisTest()
	for _, test := range []struct {
		name, code, vmError string
		gas, wantGas        uint64
		validationFailure   bool
	}{
		{"success", "00", "", 100_000, 21_000, false},
		{"revert", "60006000fd", "execution reverted", 100_000, 21_006, false},
		{"invalid opcode", "fe", "invalid opcode: INVALID", 100_000, 100_000, false},
		{"intrinsic gas rejected", "00", "", 100, 0, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// 使用独立 cache，不初始化或提交共享 App 的链状态，避免测试间污染和账户资金副作用。
			ctx := sdk.NewContext(testApp.CommitMultiStore().CacheMultiStore(),
				cmtproto.Header{Height: 1, Time: time.Unix(1_700_000_000, 0)}, true, log.NewNopLogger()).
				WithConsensusParams(cmtproto.ConsensusParams{Block: &cmtproto.BlockParams{MaxGas: 10_000_000}})
			params := evmtypes.DefaultParams()
			require.NoError(t, testApp.EVMKeeper.SetParams(ctx, params))
			cfg := &statedb.EVMConfig{Params: params, BaseFee: big.NewInt(0)}
			cfg.FeeMarketParams.NoBaseFee = true
			cfg.FeeMarketParams.MinGasMultiplier = math.LegacyZeroDec()
			txConfig := statedb.NewEmptyTxConfig()
			state := statedb.New(ctx, testApp.EVMKeeper, txConfig)
			to := common.HexToAddress("0x2222222222222222222222222222222222222222")
			state.SetCode(to, common.FromHex(test.code), tracing.CodeChangeUnspecified)
			callTracer, err := tracers.DefaultDirectory.New("callTracer", nil, json.RawMessage("{}"), evmtypes.GetEthChainConfig())
			require.NoError(t, err)
			var endErr error
			var endReceipt *gethtypes.Receipt
			original := callTracer.OnTxEnd
			callTracer.OnTxEnd = func(receipt *gethtypes.Receipt, err error) {
				endReceipt, endErr = receipt, err
				original(receipt, err)
			}
			msg := core.Message{From: common.HexToAddress("0x1111111111111111111111111111111111111111"),
				To: &to, GasLimit: test.gas, GasPrice: big.NewInt(0), GasFeeCap: big.NewInt(0), GasTipCap: big.NewInt(0), Value: big.NewInt(0)}
			result, err := testApp.EVMKeeper.ApplyMessageWithConfig(ctx, state, msg, callTracer.Hooks, false, false, cfg, txConfig, false, nil)
			if test.validationFailure {
				// 真正的交易校验失败继续传递错误；不能为修复回滚显示而吞掉所有错误。
				require.ErrorIs(t, err, core.ErrIntrinsicGas)
				require.ErrorIs(t, endErr, core.ErrIntrinsicGas)
				return
			}
			require.NoError(t, err)
			require.Nil(t, endErr, "EVM 执行失败不等于交易校验失败")
			require.NotNil(t, endReceipt)
			require.Equal(t, test.wantGas, result.GasUsed)
			require.Equal(t, test.wantGas, endReceipt.GasUsed)
			require.Equal(t, test.vmError, result.VmError)
			raw, err := callTracer.GetResult()
			require.NoError(t, err)
			var frame struct {
				GasUsed hexutil.Uint64 `json:"gasUsed"`
				Error   string         `json:"error"`
			}
			require.NoError(t, json.Unmarshal(raw, &frame))
			require.Equal(t, test.wantGas, uint64(frame.GasUsed))
			require.Equal(t, test.vmError, frame.Error)
		})
	}
}

// 显式固定回调签名，升级 geth 时应在编译期暴露 tracing API 的不兼容变化。
var _ tracing.TxEndHook = func(*gethtypes.Receipt, error) {}
