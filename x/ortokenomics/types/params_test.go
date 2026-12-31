package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDefaultParamsMatchFinalTokenomics(t *testing.T) {
	params := DefaultParams()

	require.Equal(t, "uor", params.MintDenom)
	require.Equal(t, uint64(192), params.RewardEpochSeconds)
	require.Equal(t, "1024000000000000000000000", params.StakeUnitUor)
	require.Equal(t, "129526892960497000000", params.BaseEpochRewardUor)
	require.Equal(t, "1.000000000000000000", params.RewardMultiplier)
	require.Equal(t, "0.080000000000000000", params.AnnualMintCap)
	require.Equal(t, "1024000000000000000000000", params.MinValidatorSelfBondUor)
	require.Equal(t, "10240000000000000000000000", params.PublicDelegationThresholdUor)
	require.Equal(t, "0.100000000000000000", params.CommissionMin)
	require.Equal(t, "0.300000000000000000", params.CommissionMax)
	// 默认值只影响新建验证者的建议佣金，不抬高仍为 10% 的佣金下限。
	require.Equal(t, "0.300000000000000000", params.CommissionDefault)
	// 佣金按共识时间每 7 天最多调整一次；出块频率变化不会改变墙钟等待时间。
	require.Equal(t, uint64(7*24*60*60), params.CommissionUpdateSeconds)
	require.Equal(t, "0.020000000000000000", params.CommissionMaxChange)
	require.Equal(t, uint64(86_400), params.UnbondingSeconds)
	require.False(t, params.Paused)
	require.NoError(t, params.Validate())
}

func TestParamsValidateRejectsUnsafeEconomicValues(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Params)
	}{
		{name: "空发行面额", mutate: func(p *Params) { p.MintDenom = "" }},
		{name: "非uor发行面额", mutate: func(p *Params) { p.MintDenom = "stake" }},
		{name: "零奖励周期", mutate: func(p *Params) { p.RewardEpochSeconds = 0 }},
		{name: "零质押单位", mutate: func(p *Params) { p.StakeUnitUor = "0" }},
		{name: "负基础奖励", mutate: func(p *Params) { p.BaseEpochRewardUor = "-1" }},
		{name: "负奖励倍率", mutate: func(p *Params) { p.RewardMultiplier = "-0.1" }},
		{name: "年度上限超过100%", mutate: func(p *Params) { p.AnnualMintCap = "1.000000000000000001" }},
		{name: "佣金下限高于上限", mutate: func(p *Params) { p.CommissionMin = "0.31" }},
		{name: "默认佣金低于下限", mutate: func(p *Params) { p.CommissionDefault = "0.09" }},
		{name: "佣金调整周期为零", mutate: func(p *Params) { p.CommissionUpdateSeconds = 0 }},
		{name: "佣金调整周期短于Cosmos底线", mutate: func(p *Params) { p.CommissionUpdateSeconds = 86_399 }},
		{name: "退出时间为零", mutate: func(p *Params) { p.UnbondingSeconds = 0 }},
		{name: "奖励周期溢出", mutate: func(p *Params) { p.RewardEpochSeconds = ^uint64(0) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := DefaultParams()
			tt.mutate(&params)
			require.Error(t, params.Validate())
		})
	}
}
