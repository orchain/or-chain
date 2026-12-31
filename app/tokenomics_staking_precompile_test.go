package app

import (
	"bytes"
	"math/big"
	"testing"

	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	stakingprecompile "github.com/cosmos/evm/precompiles/staking"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

func TestTokenomicsStakingPrecompileDecodesDelegateIntoSharedPolicyMessage(t *testing.T) {
	accountCodec := addresscodec.NewBech32Codec("origins")
	validatorCodec := addresscodec.NewBech32Codec("originsvaloper")
	delegatorBytes := bytes.Repeat([]byte{10}, 20)
	validatorBytes := bytes.Repeat([]byte{11}, 20)
	validator, err := validatorCodec.BytesToString(validatorBytes)
	require.NoError(t, err)
	input, err := stakingprecompile.ABI.Pack(
		stakingprecompile.DelegateMethod,
		common.BytesToAddress(delegatorBytes),
		validator,
		big.NewInt(1),
	)
	require.NoError(t, err)

	message, handled, err := decodeTokenomicsStakingCall(input, accountCodec)
	require.NoError(t, err)
	require.True(t, handled)
	delegate, ok := message.(*stakingtypes.MsgDelegate)
	require.True(t, ok)
	require.Equal(t, validator, delegate.ValidatorAddress)
	require.Equal(t, "1", delegate.Amount.Amount.String())
}
