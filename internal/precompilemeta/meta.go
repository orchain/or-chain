package precompilemeta

import (
	"encoding/json"

	"orchain/app"
	"orchain/internal/amount"
	originsprecompile "orchain/precompiles/origins"
)

// Response 是供钱包和索引器使用的 precompile 元数据，不提供应用服务或代发交易。
type Response struct {
	ChainID       ChainID             `json:"chain_id"`
	Denom         Denom               `json:"denom"`
	NativeSymbol  string              `json:"native_symbol"`
	FeeModel      string              `json:"fee_model"`
	Confirmations uint64              `json:"confirmations"`
	AmountUnit    AmountUnit          `json:"amount_unit"`
	Contracts     map[string]Contract `json:"contracts"`
	ErrorCodes    []string            `json:"error_codes"`
}

type ChainID struct {
	Cosmos string `json:"cosmos"`
	EVM    uint64 `json:"evm"`
}

type Denom struct {
	Base     string `json:"base"`
	Display  string `json:"display"`
	Decimals uint32 `json:"decimals"`
}

type AmountUnit struct {
	ORBaseDenom string `json:"or_base_denom"`
	ORDecimals  uint32 `json:"or_decimals"`
}

type Contract struct {
	Address string `json:"address"`
	ABI     []any  `json:"abi"`
}

// Metadata 返回业务 precompile 的固定地址、ABI、错误码和金额单位，供前端构造钱包交易。
func Metadata() Response {
	return Response{
		ChainID: ChainID{
			Cosmos: "origins-dev-2",
			EVM:    app.DefaultEVMChainID,
		},
		Denom: Denom{
			Base:     amount.BaseDenom,
			Display:  amount.DisplayDenom,
			Decimals: 18,
		},
		// 钱包展示 OR，费用按 EIP-1559，Cosmos EVM 一个已提交区块即作为前端默认确认口径。
		NativeSymbol:  "OR",
		FeeModel:      "eip1559",
		Confirmations: 1,
		AmountUnit: AmountUnit{
			ORBaseDenom: amount.BaseDenom,
			ORDecimals:  18,
		},
		Contracts: map[string]Contract{
			// 元数据声明接口，调用前仍需根据目标链 getAdmin 的实际返回确认已激活。
			"admin": {
				Address: originsprecompile.AdminPrecompileAddress,
				ABI:     mustJSON(originsprecompile.AdminABIJSON),
			},
			"registry": {
				Address: originsprecompile.RegistryPrecompileAddress,
				ABI:     mustJSON(originsprecompile.RegistryABIJSON),
			},
			"run": {
				Address: originsprecompile.RunPrecompileAddress,
				ABI:     mustJSON(originsprecompile.RunABIJSON),
			},
			"resource": {
				Address: originsprecompile.ResourcePrecompileAddress,
				ABI:     mustJSON(originsprecompile.ResourceABIJSON),
			},
		},
		ErrorCodes: []string{
			"ORIGIN_INVALID_ARGUMENT",
			"ORIGIN_INVALID_AMOUNT",
			"ORIGIN_UNAUTHORIZED",
			// 提交期间配置发生变化时，需要重新读取后再签名。
			"ORIGIN_STALE_PARAMS",
			"ORIGIN_INSUFFICIENT_FUNDS",
			"ORIGIN_NOT_FOUND",
			"ORIGIN_INVALID_STATE_TRANSITION",
			// 重复结算是可识别的幂等冲突，不能降级成普通状态迁移失败。
			"ORIGIN_ALREADY_SETTLED",
			"ORIGIN_INTERNAL_ERROR",
		},
	}
}

func mustJSON(raw string) []any {
	var out []any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		panic(err)
	}
	return out
}
