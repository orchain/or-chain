package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cosmossdk.io/core/address"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	ortokenomicstypes "orchain/x/ortokenomics/types"
)

const minimumExternalDelegationUOR int64 = 1_000_000_000_000_000_000

type tokenomicsParamsReader interface {
	GetParams(context.Context) (ortokenomicstypes.Params, error)
}

// newTokenomicsStakingAnteHandler 对原生 Cosmos 入口执行与 EVM guard 相同的 Staking 规则。
func newTokenomicsStakingAnteHandler(next sdk.AnteHandler, policy tokenomicsStakingPolicy) sdk.AnteHandler {
	return func(ctx sdk.Context, tx sdk.Tx, simulate bool) (sdk.Context, error) {
		if tx == nil {
			return ctx, fmt.Errorf("transaction cannot be nil")
		}
		if err := rejectConflictingTokenomicsStakingChanges(tx.GetMsgs(), policy); err != nil {
			return ctx, err
		}
		traversal := &platformExecutorMessageTraversal{}
		for _, message := range tx.GetMsgs() {
			if err := validateTokenomicsStakingMessage(ctx, message, policy, 1, traversal); err != nil {
				return ctx, err
			}
		}
		return next(ctx, tx, simulate)
	}
}

// validateTokenomicsStakingMessage 检查 authz 嵌套 Staking，并按类型前缀拒绝禁用的治理消息。
func validateTokenomicsStakingMessage(ctx sdk.Context, message sdk.Msg, policy tokenomicsStakingPolicy, level int, traversal *platformExecutorMessageTraversal) error {
	if isNilSDKMessage(message) {
		return fmt.Errorf("tokenomics staking message cannot be nil")
	}
	if err := traversal.enter(level); err != nil {
		return err
	}
	// 社区治理与 Group 治理写入已关闭，协议参数和升级计划由 Admin Wallet 管理。
	// 这里按稳定的 protobuf type URL 前缀拒绝全部 x/gov 与 x/group 写消息；递归遍历还会覆盖
	// authz 包装，避免已保存的延迟提案在执行时绕过最新质押和佣金规则。
	if strings.HasPrefix(sdk.MsgTypeURL(message), "/cosmos.gov.") {
		return fmt.Errorf("community governance is disabled; protocol changes are controlled by the admin wallet")
	}
	if strings.HasPrefix(sdk.MsgTypeURL(message), "/cosmos.group.") {
		return fmt.Errorf("group governance is disabled; protocol changes are controlled by the admin wallet")
	}
	if err := policy.ValidateSDKMessage(ctx, message); err != nil {
		return err
	}

	var nested []sdk.Msg
	var err error
	switch msg := message.(type) {
	case *authz.MsgExec:
		nested, err = msg.GetMessages()
	case *govv1.MsgSubmitProposal:
		nested, err = msg.GetMsgs()
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("unpack nested tokenomics staking messages: %w", err)
	}
	if err := traversal.reserveChildren(len(nested)); err != nil {
		return err
	}
	for _, child := range nested {
		if err := validateTokenomicsStakingMessage(ctx, child, policy, level+1, traversal); err != nil {
			return err
		}
	}
	return nil
}

// tokenomicsStakingChanges 只记录会造成“用交易前状态通过门槛、执行后状态却不满足门槛”的两类变化。
// 它不复制 Cosmos Staking 的余额、Shares 和排队状态机，避免为一个组合攻击面引入第二套共识逻辑。
type tokenomicsStakingChanges struct {
	selfBondReductions map[string]struct{}
	publicAdditions    map[string]struct{}
}

// rejectConflictingTokenomicsStakingChanges 拒绝同一交易同时降低某 Validator 的 Owner 自质押，
// 又向该 Validator 新增外部质押。Ante 中逐条读取的是同一份交易前状态；若不做整笔检查，
// 后一条 Delegate 会错误复用前一条 Undelegate/Redelegate 执行前的 10,240,000 OR 门槛状态。
func rejectConflictingTokenomicsStakingChanges(messages []sdk.Msg, policy tokenomicsStakingPolicy) error {
	changes := tokenomicsStakingChanges{
		selfBondReductions: make(map[string]struct{}),
		publicAdditions:    make(map[string]struct{}),
	}
	traversal := &platformExecutorMessageTraversal{}
	for _, message := range messages {
		if err := collectTokenomicsStakingChanges(message, policy, 1, traversal, &changes); err != nil {
			return err
		}
	}
	for validator := range changes.selfBondReductions {
		if _, exists := changes.publicAdditions[validator]; exists {
			return fmt.Errorf("same transaction cannot reduce validator owner self bond and add public delegation to that validator")
		}
	}
	return nil
}

// collectTokenomicsStakingChanges 递归展开 Authz MsgExec；x/gov 和 x/group 会由后续统一禁用，
// 因此不在这里重复解包。遍历复用应用现有的深度和 1024 节点预算，避免嵌套 Any 放大 Ante 成本。
func collectTokenomicsStakingChanges(
	message sdk.Msg,
	policy tokenomicsStakingPolicy,
	level int,
	traversal *platformExecutorMessageTraversal,
	changes *tokenomicsStakingChanges,
) error {
	if isNilSDKMessage(message) {
		return fmt.Errorf("tokenomics staking message cannot be nil")
	}
	if err := traversal.enter(level); err != nil {
		return err
	}

	switch msg := message.(type) {
	case *stakingtypes.MsgUndelegate:
		validator, owner, err := policy.validatorOwnerKey(msg.DelegatorAddress, msg.ValidatorAddress)
		if err != nil {
			return err
		}
		if owner {
			changes.selfBondReductions[validator] = struct{}{}
		}
	case *stakingtypes.MsgBeginRedelegate:
		source, sourceOwner, err := policy.validatorOwnerKey(msg.DelegatorAddress, msg.ValidatorSrcAddress)
		if err != nil {
			return err
		}
		if sourceOwner {
			changes.selfBondReductions[source] = struct{}{}
		}
		destination, destinationOwner, err := policy.validatorOwnerKey(msg.DelegatorAddress, msg.ValidatorDstAddress)
		if err != nil {
			return err
		}
		if !destinationOwner {
			changes.publicAdditions[destination] = struct{}{}
		}
	case *stakingtypes.MsgDelegate:
		validator, owner, err := policy.validatorOwnerKey(msg.DelegatorAddress, msg.ValidatorAddress)
		if err != nil {
			return err
		}
		if !owner {
			changes.publicAdditions[validator] = struct{}{}
		}
	case *stakingtypes.MsgCancelUnbondingDelegation:
		validator, owner, err := policy.validatorOwnerKey(msg.DelegatorAddress, msg.ValidatorAddress)
		if err != nil {
			return err
		}
		if !owner {
			changes.publicAdditions[validator] = struct{}{}
		}
	case *authz.MsgExec:
		nested, err := msg.GetMessages()
		if err != nil {
			return fmt.Errorf("unpack authz tokenomics staking messages: %w", err)
		}
		if err := traversal.reserveChildren(len(nested)); err != nil {
			return err
		}
		for _, child := range nested {
			if err := collectTokenomicsStakingChanges(child, policy, level+1, traversal, changes); err != nil {
				return err
			}
		}
	}
	return nil
}

// validatorOwnerKey 把账户地址和 valoper 地址都规范为底层 20 字节，返回稳定的 Validator map key，
// 并判断 delegator 是否就是该 Validator Owner。不能比较 Bech32 字符串，因为两者 HRP 不同。
func (p tokenomicsStakingPolicy) validatorOwnerKey(delegatorValue, validatorValue string) (string, bool, error) {
	if p.staking == nil || p.accountCodec == nil {
		return "", false, fmt.Errorf("tokenomics staking policy codecs are not configured")
	}
	delegatorBytes, err := p.accountCodec.StringToBytes(delegatorValue)
	if err != nil {
		return "", false, fmt.Errorf("decode delegator address: %w", err)
	}
	validatorBytes, err := p.staking.ValidatorAddressCodec().StringToBytes(validatorValue)
	if err != nil {
		return "", false, fmt.Errorf("decode validator address: %w", err)
	}
	return string(validatorBytes), bytes.Equal(delegatorBytes, validatorBytes), nil
}

type tokenomicsStakingView interface {
	ValidatorAddressCodec() address.Codec
	GetValidator(context.Context, sdk.ValAddress) (stakingtypes.Validator, error)
	GetDelegation(context.Context, sdk.AccAddress, sdk.ValAddress) (stakingtypes.Delegation, error)
}

// tokenomicsStakingPolicy 是 Cosmos 消息与 EVM Staking precompile 共用的只读准入规则。
type tokenomicsStakingPolicy struct {
	staking      tokenomicsStakingView
	params       tokenomicsParamsReader
	accountCodec address.Codec
}

// ValidateSDKMessage 只验证 OR 业务约束，标准余额、签名和 Staking 状态校验继续交给 SDK。
func (p tokenomicsStakingPolicy) ValidateSDKMessage(ctx context.Context, message sdk.Msg) error {
	params, err := p.params.GetParams(ctx)
	if err != nil {
		return fmt.Errorf("read tokenomics params: %w", err)
	}
	minimumSelfBond, _ := math.NewIntFromString(params.MinValidatorSelfBondUor)

	switch msg := message.(type) {
	case *stakingtypes.MsgCreateValidator:
		if msg == nil {
			return fmt.Errorf("create validator message cannot be nil")
		}
		if msg.Value.Denom != params.MintDenom || msg.Value.Amount.LT(minimumSelfBond) {
			return fmt.Errorf("validator self bond must be at least %s %s", minimumSelfBond, params.MintDenom)
		}
		if msg.MinSelfDelegation.IsNil() || msg.MinSelfDelegation.LT(minimumSelfBond) {
			return fmt.Errorf("validator min self delegation must be at least %s", minimumSelfBond)
		}
		return validateInitialCommission(params, msg.Commission)

	case *stakingtypes.MsgEditValidator:
		if msg == nil {
			return fmt.Errorf("edit validator message cannot be nil")
		}
		if msg.MinSelfDelegation != nil && msg.MinSelfDelegation.LT(minimumSelfBond) {
			return fmt.Errorf("validator min self delegation must not be less than %s", minimumSelfBond)
		}
		if msg.CommissionRate == nil {
			return nil
		}
		if err := validateCommissionRate(params, *msg.CommissionRate); err != nil {
			return err
		}
		validator, err := p.validator(ctx, msg.ValidatorAddress)
		if err != nil {
			return err
		}
		now := sdk.UnwrapSDKContext(ctx).BlockTime()
		if now.Before(validator.Commission.UpdateTime.Add(time.Duration(params.CommissionUpdateSeconds) * time.Second)) {
			return fmt.Errorf("validator commission can only change once every %d seconds (7 days by default)", params.CommissionUpdateSeconds)
		}
		maxChange, _ := math.LegacyNewDecFromStr(params.CommissionMaxChange)
		if msg.CommissionRate.Sub(validator.Commission.Rate).Abs().GT(maxChange) {
			return fmt.Errorf("validator commission change must not exceed %s", maxChange)
		}
		return nil

	case *stakingtypes.MsgDelegate:
		if msg == nil {
			return fmt.Errorf("delegate message cannot be nil")
		}
		return p.validatePublicDelegation(ctx, params, msg.DelegatorAddress, msg.ValidatorAddress, msg.Amount)
	case *stakingtypes.MsgBeginRedelegate:
		if msg == nil {
			return fmt.Errorf("redelegate message cannot be nil")
		}
		return p.validatePublicDelegation(ctx, params, msg.DelegatorAddress, msg.ValidatorDstAddress, msg.Amount)
	case *stakingtypes.MsgCancelUnbondingDelegation:
		if msg == nil {
			return fmt.Errorf("cancel unbonding delegation message cannot be nil")
		}
		return p.validatePublicDelegation(ctx, params, msg.DelegatorAddress, msg.ValidatorAddress, msg.Amount)
	default:
		return nil
	}
}

func validateInitialCommission(params ortokenomicstypes.Params, commission stakingtypes.CommissionRates) error {
	if err := validateCommissionRate(params, commission.Rate); err != nil {
		return err
	}
	maximum, _ := math.LegacyNewDecFromStr(params.CommissionMax)
	maxChange, _ := math.LegacyNewDecFromStr(params.CommissionMaxChange)
	if commission.MaxRate.GT(maximum) {
		return fmt.Errorf("validator commission max rate must not exceed %s", maximum)
	}
	if commission.MaxChangeRate.GT(maxChange) {
		return fmt.Errorf("validator commission max change must not exceed %s", maxChange)
	}
	return nil
}

func validateCommissionRate(params ortokenomicstypes.Params, rate math.LegacyDec) error {
	minimum, _ := math.LegacyNewDecFromStr(params.CommissionMin)
	maximum, _ := math.LegacyNewDecFromStr(params.CommissionMax)
	if rate.LT(minimum) || rate.GT(maximum) {
		return fmt.Errorf("validator commission must be between %s and %s", minimum, maximum)
	}
	return nil
}

func (p tokenomicsStakingPolicy) validatePublicDelegation(
	ctx context.Context,
	params ortokenomicstypes.Params,
	delegatorValue string,
	validatorValue string,
	amount sdk.Coin,
) error {
	if p.staking == nil || p.accountCodec == nil {
		return fmt.Errorf("tokenomics staking policy codecs are not configured")
	}
	delegatorBytes, err := p.accountCodec.StringToBytes(delegatorValue)
	if err != nil {
		return fmt.Errorf("decode delegator address: %w", err)
	}
	validatorBytes, err := p.staking.ValidatorAddressCodec().StringToBytes(validatorValue)
	if err != nil {
		return fmt.Errorf("decode validator address: %w", err)
	}
	if bytes.Equal(delegatorBytes, validatorBytes) {
		return nil
	}

	// 协议规定的最小外部委托为 1 OR。OR 主币固定使用 18 位精度，
	// 因此 1 OR 等于 10^18 uor；Owner 给自己追加自质押在上方已经放行，不受此外部门槛约束。
	minimumExternalDelegation := math.NewInt(minimumExternalDelegationUOR)
	if amount.Denom != params.MintDenom || amount.Amount.LT(minimumExternalDelegation) {
		return fmt.Errorf("external delegation must be at least 1 OR (%s %s)", minimumExternalDelegation, params.MintDenom)
	}

	validator, err := p.staking.GetValidator(ctx, sdk.ValAddress(validatorBytes))
	if err != nil {
		return fmt.Errorf("read validator: %w", err)
	}
	selfDelegation, err := p.staking.GetDelegation(ctx, sdk.AccAddress(validatorBytes), sdk.ValAddress(validatorBytes))
	if err != nil && !errors.Is(err, stakingtypes.ErrNoDelegation) {
		return fmt.Errorf("read validator self delegation: %w", err)
	}
	selfTokens := math.ZeroInt()
	if err == nil {
		selfTokens = validator.TokensFromSharesTruncated(selfDelegation.Shares).TruncateInt()
	}
	threshold, _ := math.NewIntFromString(params.PublicDelegationThresholdUor)
	if selfTokens.LT(threshold) {
		return fmt.Errorf("validator public delegation requires owner self bond of at least %s %s", threshold, params.MintDenom)
	}
	return nil
}

func (p tokenomicsStakingPolicy) validator(ctx context.Context, validatorValue string) (stakingtypes.Validator, error) {
	if p.staking == nil {
		return stakingtypes.Validator{}, fmt.Errorf("tokenomics staking policy is not configured")
	}
	validatorBytes, err := p.staking.ValidatorAddressCodec().StringToBytes(validatorValue)
	if err != nil {
		return stakingtypes.Validator{}, fmt.Errorf("decode validator address: %w", err)
	}
	validator, err := p.staking.GetValidator(ctx, sdk.ValAddress(validatorBytes))
	if err != nil {
		return stakingtypes.Validator{}, fmt.Errorf("read validator: %w", err)
	}
	return validator, nil
}
