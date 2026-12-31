package cmd

import (
	"encoding/json"
	"testing"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/x/mint"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	"github.com/stretchr/testify/require"

	"orchain/app"
)

// TestMintGenesisCompatibility 保证旧创世文件缺字段可校验，同时不扩大非法参数的接受范围。
func TestMintGenesisCompatibility(t *testing.T) {
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	basic := newOriginsGenesisModuleBasic(mint.AppModuleBasic{}, app.EnsureOriginsMintGenesis)
	for _, tc := range []struct {
		name           string
		maxSupply      string
		maxSupplyField string
		badRate        bool
		missingRate    bool
		unknownParam   bool
		wantError      bool
	}{
		{name: "legacy_missing_max_supply"},
		{name: "zero_max_supply", maxSupply: `"0"`},
		{name: "positive_max_supply", maxSupply: `"1000000"`},
		{name: "negative_max_supply", maxSupply: `"-1"`, wantError: true},
		{name: "null_max_supply", maxSupply: `null`, wantError: true},
		{name: "empty_max_supply", maxSupply: `""`, wantError: true},
		{name: "malformed_max_supply", maxSupply: `"invalid"`, wantError: true},
		{name: "positive_camel_case_max_supply", maxSupply: `"1000000"`, maxSupplyField: "maxSupply"},
		{name: "null_camel_case_max_supply", maxSupply: `null`, maxSupplyField: "maxSupply", wantError: true},
		{name: "legacy_invalid_inflation", badRate: true, wantError: true},
		{name: "legacy_missing_inflation", missingRate: true, wantError: true},
		{name: "legacy_unknown_parameter", unknownParam: true, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 使用真实 SDK 默认状态构造旧格式；仅删除待兼容字段，避免以伪造替身掩盖解码行为。
			var state map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(cdc.MustMarshalJSON(minttypes.DefaultGenesisState()), &state))
			var params map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(state["params"], &params))
			delete(params, "max_supply")
			if tc.maxSupply != "" {
				field := tc.maxSupplyField
				if field == "" {
					field = "max_supply"
				}
				params[field] = json.RawMessage(tc.maxSupply)
			}
			if tc.badRate {
				params["inflation_rate_change"] = json.RawMessage(`"-0.1"`)
			}
			if tc.missingRate {
				delete(params, "inflation_rate_change")
			}
			if tc.unknownParam {
				params["unknown_parameter"] = json.RawMessage(`"0"`)
			}
			var err error
			state["params"], err = json.Marshal(params)
			require.NoError(t, err)
			raw, err := json.Marshal(state)
			require.NoError(t, err)
			original := append([]byte(nil), raw...)

			// 回归点是命令实际使用的模块校验包装器；验证过程不得改写调用者的原始 Genesis 字节。
			require.NotPanics(t, func() {
				err = basic.ValidateGenesis(cdc, nil, raw)
			})
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, original, raw)
		})
	}
}
