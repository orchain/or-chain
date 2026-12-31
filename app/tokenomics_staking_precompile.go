package app

import (
	"fmt"

	"cosmossdk.io/core/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	precompilecommon "github.com/cosmos/evm/precompiles/common"
	stakingprecompile "github.com/cosmos/evm/precompiles/staking"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	corevm "github.com/ethereum/go-ethereum/core/vm"

	ortokenomicstypes "orchain/x/ortokenomics/types"
)

// tokenomicsStakingPrecompileGuard 在官方 Staking precompile 写状态前执行共享准入策略。
type tokenomicsStakingPrecompileGuard struct {
	inner        corevm.PrecompiledContract
	policy       tokenomicsStakingPolicy
	accountCodec address.Codec
}

// Name 沿用官方质押预编译名称，使权限包装层保持 geth 1.17 接口兼容。
func (g tokenomicsStakingPrecompileGuard) Name() string {
	return (stakingprecompile.Precompile{}).Name()
}

func newTokenomicsStakingPrecompileGuard(inner corevm.PrecompiledContract, policy tokenomicsStakingPolicy, accountCodec address.Codec) *tokenomicsStakingPrecompileGuard {
	return &tokenomicsStakingPrecompileGuard{inner: inner, policy: policy, accountCodec: accountCodec}
}

func (g tokenomicsStakingPrecompileGuard) Address() common.Address {
	if g.inner == nil {
		return common.HexToAddress(evmtypes.StakingPrecompileAddress)
	}
	return g.inner.Address()
}

func (g tokenomicsStakingPrecompileGuard) RequiredGas(input []byte) uint64 {
	if g.inner == nil {
		return 0
	}
	return g.inner.RequiredGas(input)
}

func (g tokenomicsStakingPrecompileGuard) Run(evm *corevm.EVM, contract *corevm.Contract, readonly bool) ([]byte, error) {
	if g.inner == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: staking precompile guard has no inner precompile")
	}
	if evm == nil || contract == nil {
		return nil, fmt.Errorf("ORIGIN_INTERNAL_ERROR: staking precompile guard received nil execution context")
	}
	message, handled, err := decodeTokenomicsStakingCall(contract.Input, g.accountCodec)
	if err != nil || !handled {
		// ABI 或标准参数错误交回官方实现，保持钱包看到的原始错误语义。
		return g.inner.Run(evm, contract, readonly)
	}
	contextProvider, ok := evm.StateDB.(interface{ GetContext() sdk.Context })
	if !ok {
		return precompilecommon.ReturnRevertError(evm, fmt.Errorf("ORIGIN_INTERNAL_ERROR: staking precompile state database does not expose SDK context"))
	}
	if err := g.policy.ValidateSDKMessage(contextProvider.GetContext(), message); err != nil {
		return precompilecommon.ReturnRevertError(evm, fmt.Errorf("ORIGIN_UNAUTHORIZED: %w", err))
	}
	return g.inner.Run(evm, contract, readonly)
}

// decodeTokenomicsStakingCall 只解码会新增 Validator、修改佣金或增加目标质押的写方法。
func decodeTokenomicsStakingCall(input []byte, accountCodec address.Codec) (sdk.Msg, bool, error) {
	if len(input) < 4 {
		return nil, false, nil
	}
	method, err := stakingprecompile.ABI.MethodById(input[:4])
	if err != nil {
		return nil, false, nil
	}
	args, err := method.Inputs.Unpack(input[4:])
	if err != nil {
		return nil, true, err
	}
	denom := ortokenomicstypes.DefaultParams().MintDenom
	switch method.Name {
	case stakingprecompile.CreateValidatorMethod:
		msg, _, err := stakingprecompile.NewMsgCreateValidator(args, denom, accountCodec)
		return msg, true, err
	case stakingprecompile.EditValidatorMethod:
		msg, _, err := stakingprecompile.NewMsgEditValidator(args)
		return msg, true, err
	case stakingprecompile.DelegateMethod:
		msg, _, err := stakingprecompile.NewMsgDelegate(args, denom, accountCodec)
		return msg, true, err
	case stakingprecompile.RedelegateMethod:
		msg, _, err := stakingprecompile.NewMsgRedelegate(args, denom, accountCodec)
		return msg, true, err
	case stakingprecompile.CancelUnbondingDelegationMethod:
		msg, _, err := stakingprecompile.NewMsgCancelUnbondingDelegation(args, denom, accountCodec)
		return msg, true, err
	default:
		return nil, false, nil
	}
}

var _ corevm.PrecompiledContract = (*tokenomicsStakingPrecompileGuard)(nil)
