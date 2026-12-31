package app

import (
	"bytes"
	"context"
	"testing"
	"time"

	"cosmossdk.io/core/address"
	"cosmossdk.io/math"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	ortokenomicstypes "orchain/x/ortokenomics/types"
)

type policyParamsReader struct{ params ortokenomicstypes.Params }

func (p policyParamsReader) GetParams(context.Context) (ortokenomicstypes.Params, error) {
	return p.params, nil
}

type policyStakingView struct {
	validatorCodec address.Codec
	validator      stakingtypes.Validator
	delegation     stakingtypes.Delegation
}

func (p policyStakingView) ValidatorAddressCodec() address.Codec { return p.validatorCodec }
func (p policyStakingView) GetValidator(context.Context, sdk.ValAddress) (stakingtypes.Validator, error) {
	return p.validator, nil
}
func (p policyStakingView) GetDelegation(context.Context, sdk.AccAddress, sdk.ValAddress) (stakingtypes.Delegation, error) {
	return p.delegation, nil
}

func TestTokenomicsStakingPolicyCreateValidator(t *testing.T) {
	params := ortokenomicstypes.DefaultParams()
	policy := tokenomicsStakingPolicy{params: policyParamsReader{params: params}}
	minimum, ok := math.NewIntFromString(params.MinValidatorSelfBondUor)
	require.True(t, ok)
	commission := stakingtypes.NewCommissionRates(math.LegacyMustNewDecFromStr("0.20"), math.LegacyMustNewDecFromStr("0.30"), math.LegacyMustNewDecFromStr("0.02"))
	msg := &stakingtypes.MsgCreateValidator{
		Value:             sdk.NewCoin(params.MintDenom, minimum.SubRaw(1)),
		MinSelfDelegation: minimum,
		Commission:        commission,
	}
	require.ErrorContains(t, policy.ValidateSDKMessage(context.Background(), msg), "self bond")
	msg.Value.Amount = minimum
	require.NoError(t, policy.ValidateSDKMessage(context.Background(), msg))
	msg.Commission.Rate = math.LegacyMustNewDecFromStr("0.31")
	require.ErrorContains(t, policy.ValidateSDKMessage(context.Background(), msg), "commission")
}

func TestTokenomicsStakingPolicyExternalDelegationThreshold(t *testing.T) {
	params := ortokenomicstypes.DefaultParams()
	threshold, ok := math.NewIntFromString(params.PublicDelegationThresholdUor)
	require.True(t, ok)
	ownerBytes := bytes.Repeat([]byte{7}, 20)
	delegatorBytes := bytes.Repeat([]byte{8}, 20)
	accountCodec := addresscodec.NewBech32Codec("origins")
	validatorCodec := addresscodec.NewBech32Codec("originsvaloper")
	owner, _ := accountCodec.BytesToString(ownerBytes)
	delegator, _ := accountCodec.BytesToString(delegatorBytes)
	validatorAddress, _ := validatorCodec.BytesToString(ownerBytes)
	view := policyStakingView{
		validatorCodec: validatorCodec,
		validator:      stakingtypes.Validator{Tokens: threshold, DelegatorShares: math.LegacyNewDecFromInt(threshold)},
		delegation:     stakingtypes.Delegation{Shares: math.LegacyNewDecFromInt(threshold.SubRaw(1))},
	}
	policy := tokenomicsStakingPolicy{staking: view, params: policyParamsReader{params: params}, accountCodec: accountCodec}

	// 该测试只验证 Owner 自质押开放门槛，因此使用满足“最小外部委托 1 OR”的金额，
	// 避免更早的金额校验掩盖公众委托门槛结果。
	msg := &stakingtypes.MsgDelegate{
		DelegatorAddress: delegator,
		ValidatorAddress: validatorAddress,
		Amount:           sdk.NewCoin(params.MintDenom, math.NewInt(minimumExternalDelegationUOR)),
	}
	require.ErrorContains(t, policy.ValidateSDKMessage(context.Background(), msg), "public delegation")
	msg.DelegatorAddress = owner
	require.NoError(t, policy.ValidateSDKMessage(context.Background(), msg), "Owner 始终可以向自己的 Validator 增加质押")
	msg.DelegatorAddress = delegator
	view.delegation.Shares = math.LegacyNewDecFromInt(threshold)
	policy.staking = view
	require.NoError(t, policy.ValidateSDKMessage(context.Background(), msg))
}

func TestTokenomicsStakingPolicyExternalDelegationMinimumAmount(t *testing.T) {
	params := ortokenomicstypes.DefaultParams()
	threshold, ok := math.NewIntFromString(params.PublicDelegationThresholdUor)
	require.True(t, ok)
	ownerBytes := bytes.Repeat([]byte{10}, 20)
	delegatorBytes := bytes.Repeat([]byte{11}, 20)
	accountCodec := addresscodec.NewBech32Codec("origins")
	validatorCodec := addresscodec.NewBech32Codec("originsvaloper")
	owner, err := accountCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	delegator, err := accountCodec.BytesToString(delegatorBytes)
	require.NoError(t, err)
	validatorAddress, err := validatorCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	view := policyStakingView{
		validatorCodec: validatorCodec,
		validator:      stakingtypes.Validator{Tokens: threshold, DelegatorShares: math.LegacyNewDecFromInt(threshold)},
		delegation:     stakingtypes.Delegation{Shares: math.LegacyNewDecFromInt(threshold)},
	}
	policy := tokenomicsStakingPolicy{staking: view, params: policyParamsReader{params: params}, accountCodec: accountCodec}

	// 外部委托的最小值为 1 OR，即 10^18 uor。
	// 当前测试使用已达到公众委托门槛的 Validator，确保失败原因只可能是委托金额不足，而不是开放门槛。
	minimumExternalDelegation := math.NewInt(1_000_000_000_000_000_000)
	tests := []struct {
		name  string
		build func(amount math.Int) sdk.Msg
	}{
		{
			name: "直接委托",
			build: func(amount math.Int) sdk.Msg {
				return &stakingtypes.MsgDelegate{
					DelegatorAddress: delegator,
					ValidatorAddress: validatorAddress,
					Amount:           sdk.NewCoin(params.MintDenom, amount),
				}
			},
		},
		{
			name: "转委托到目标节点",
			build: func(amount math.Int) sdk.Msg {
				return &stakingtypes.MsgBeginRedelegate{
					DelegatorAddress:    delegator,
					ValidatorSrcAddress: validatorAddress,
					ValidatorDstAddress: validatorAddress,
					Amount:              sdk.NewCoin(params.MintDenom, amount),
				}
			},
		},
		{
			name: "取消退出并重新质押",
			build: func(amount math.Int) sdk.Msg {
				return &stakingtypes.MsgCancelUnbondingDelegation{
					DelegatorAddress: delegator,
					ValidatorAddress: validatorAddress,
					Amount:           sdk.NewCoin(params.MintDenom, amount),
				}
			},
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			require.ErrorContains(t, policy.ValidateSDKMessage(context.Background(), testCase.build(minimumExternalDelegation.SubRaw(1))), "at least 1 OR")
			require.NoError(t, policy.ValidateSDKMessage(context.Background(), testCase.build(minimumExternalDelegation)))
		})
	}

	// Owner 自质押不是“外部委托”，不受 1 OR 外部委托门槛限制。
	ownerMsg := &stakingtypes.MsgDelegate{
		DelegatorAddress: owner,
		ValidatorAddress: validatorAddress,
		Amount:           sdk.NewCoin(params.MintDenom, math.OneInt()),
	}
	require.NoError(t, policy.ValidateSDKMessage(context.Background(), ownerMsg))
}

func TestTokenomicsAnteRejectsGovernanceMessagesWhileGovernanceIsDisabled(t *testing.T) {
	params := ortokenomicstypes.DefaultParams()
	voterBytes := bytes.Repeat([]byte{12}, 20)
	voter, err := addresscodec.NewBech32Codec("origins").BytesToString(voterBytes)
	require.NoError(t, err)
	message := &govv1.MsgVote{ProposalId: 1, Voter: voter, Option: govv1.OptionYes}

	// 保留 x/gov 模块供后续升级使用，当前协议参数由 Admin Wallet 管理，
	// 因此任何原生治理写消息都必须在进入 MsgServer 前被统一 Ante 拒绝。
	err = validateTokenomicsStakingMessage(
		sdk.Context{},
		message,
		tokenomicsStakingPolicy{params: policyParamsReader{params: params}},
		1,
		&platformExecutorMessageTraversal{},
	)
	require.ErrorContains(t, err, "community governance is disabled")
}

func TestTokenomicsStakingPolicyCommissionWindowAndChange(t *testing.T) {
	params := ortokenomicstypes.DefaultParams()
	validatorCodec := addresscodec.NewBech32Codec("originsvaloper")
	validatorBytes := bytes.Repeat([]byte{9}, 20)
	validatorAddress, _ := validatorCodec.BytesToString(validatorBytes)
	current := math.LegacyMustNewDecFromStr("0.20")
	commission := stakingtypes.NewCommission(current, math.LegacyMustNewDecFromStr("0.30"), math.LegacyMustNewDecFromStr("0.02"))
	commission.UpdateTime = time.Unix(100, 0)
	view := policyStakingView{
		validatorCodec: validatorCodec,
		validator:      stakingtypes.Validator{Commission: commission},
	}
	policy := tokenomicsStakingPolicy{staking: view, params: policyParamsReader{params: params}}
	next := math.LegacyMustNewDecFromStr("0.22")
	msg := &stakingtypes.MsgEditValidator{ValidatorAddress: validatorAddress, CommissionRate: &next}

	// 从上次修改后的第 604799 秒仍未满 7 天；第 604800 秒才允许再次调整。
	require.ErrorContains(t, policy.ValidateSDKMessage(sdk.Context{}.WithBlockTime(time.Unix(100+604_799, 0)), msg), "7 days")
	require.NoError(t, policy.ValidateSDKMessage(sdk.Context{}.WithBlockTime(time.Unix(100+604_800, 0)), msg))
	tooLarge := math.LegacyMustNewDecFromStr("0.23")
	msg.CommissionRate = &tooLarge
	require.ErrorContains(t, policy.ValidateSDKMessage(sdk.Context{}.WithBlockTime(time.Unix(100+604_800, 0)), msg), "change")
}

func TestTokenomicsAnteRejectsSelfBondReductionAndPublicDelegationInSameTransaction(t *testing.T) {
	params := ortokenomicstypes.DefaultParams()
	threshold, ok := math.NewIntFromString(params.PublicDelegationThresholdUor)
	require.True(t, ok)
	ownerBytes := bytes.Repeat([]byte{20}, 20)
	delegatorBytes := bytes.Repeat([]byte{21}, 20)
	accountCodec := addresscodec.NewBech32Codec("origins")
	validatorCodec := addresscodec.NewBech32Codec("originsvaloper")
	owner, err := accountCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	delegator, err := accountCodec.BytesToString(delegatorBytes)
	require.NoError(t, err)
	validator, err := validatorCodec.BytesToString(ownerBytes)
	require.NoError(t, err)
	view := policyStakingView{
		validatorCodec: validatorCodec,
		validator:      stakingtypes.Validator{Tokens: threshold, DelegatorShares: math.LegacyNewDecFromInt(threshold)},
		delegation:     stakingtypes.Delegation{Shares: math.LegacyNewDecFromInt(threshold)},
	}
	policy := tokenomicsStakingPolicy{staking: view, params: policyParamsReader{params: params}, accountCodec: accountCodec}
	messages := []sdk.Msg{
		&stakingtypes.MsgUndelegate{
			DelegatorAddress: owner,
			ValidatorAddress: validator,
			Amount:           sdk.NewCoin(params.MintDenom, math.NewInt(minimumExternalDelegationUOR)),
		},
		&stakingtypes.MsgDelegate{
			DelegatorAddress: delegator,
			ValidatorAddress: validator,
			Amount:           sdk.NewCoin(params.MintDenom, math.NewInt(minimumExternalDelegationUOR)),
		},
	}
	calledNext := false
	handler := newTokenomicsStakingAnteHandler(func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
		calledNext = true
		return ctx, nil
	}, policy)

	// 两条消息单独用交易前状态校验都会通过，但顺序执行后的公众委托可能落在已经降低自质押的节点上；
	// 整笔交易必须在进入标准 Ante 前直接拒绝，不能让第二条消息复用旧状态。
	_, err = handler(sdk.Context{}, platformExecutorTestTx{msgs: messages}, false)
	require.ErrorContains(t, err, "same transaction")
	require.False(t, calledNext)
}

func TestTokenomicsAnteRejectsSelfRedelegationAndPublicDelegationToSourceInSameTransaction(t *testing.T) {
	params := ortokenomicstypes.DefaultParams()
	threshold, ok := math.NewIntFromString(params.PublicDelegationThresholdUor)
	require.True(t, ok)
	sourceOwnerBytes := bytes.Repeat([]byte{22}, 20)
	destinationOwnerBytes := bytes.Repeat([]byte{23}, 20)
	externalBytes := bytes.Repeat([]byte{24}, 20)
	accountCodec := addresscodec.NewBech32Codec("origins")
	validatorCodec := addresscodec.NewBech32Codec("originsvaloper")
	sourceOwner, err := accountCodec.BytesToString(sourceOwnerBytes)
	require.NoError(t, err)
	external, err := accountCodec.BytesToString(externalBytes)
	require.NoError(t, err)
	sourceValidator, err := validatorCodec.BytesToString(sourceOwnerBytes)
	require.NoError(t, err)
	destinationValidator, err := validatorCodec.BytesToString(destinationOwnerBytes)
	require.NoError(t, err)
	view := policyStakingView{
		validatorCodec: validatorCodec,
		validator:      stakingtypes.Validator{Tokens: threshold, DelegatorShares: math.LegacyNewDecFromInt(threshold)},
		delegation:     stakingtypes.Delegation{Shares: math.LegacyNewDecFromInt(threshold)},
	}
	policy := tokenomicsStakingPolicy{staking: view, params: policyParamsReader{params: params}, accountCodec: accountCodec}
	messages := []sdk.Msg{
		&stakingtypes.MsgBeginRedelegate{
			DelegatorAddress:    sourceOwner,
			ValidatorSrcAddress: sourceValidator,
			ValidatorDstAddress: destinationValidator,
			Amount:              sdk.NewCoin(params.MintDenom, math.NewInt(minimumExternalDelegationUOR)),
		},
		&stakingtypes.MsgDelegate{
			DelegatorAddress: external,
			ValidatorAddress: sourceValidator,
			Amount:           sdk.NewCoin(params.MintDenom, math.NewInt(minimumExternalDelegationUOR)),
		},
	}
	handler := newTokenomicsStakingAnteHandler(func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
		return ctx, nil
	}, policy)

	// 自转委托会降低源节点 Owner 自质押，与 Undelegate 一样不能和向源节点新增外部质押打包执行。
	_, err = handler(sdk.Context{}, platformExecutorTestTx{msgs: messages}, false)
	require.ErrorContains(t, err, "same transaction")
}
