package app

import (
	"bytes"
	"testing"

	"github.com/cosmos/cosmos-sdk/codec"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/stretchr/testify/require"

	ortokenomicstypes "orchain/x/ortokenomics/types"
)

func TestConfigureOriginsTokenomicsAdminGenesisRequiresExplicitSignableWallet(t *testing.T) {
	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	genesis := GenesisState{ortokenomicstypes.ModuleName: cdc.MustMarshalJSON(ortokenomicstypes.DefaultGenesis())}
	admin, err := addresscodec.NewBech32Codec(AccountAddressPrefix).BytesToString(bytes.Repeat([]byte{12}, 20))
	require.NoError(t, err)

	require.NoError(t, ConfigureOriginsTokenomicsAdminGenesis(cdc, genesis, admin))
	var state ortokenomicstypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[ortokenomicstypes.ModuleName], &state)
	require.Equal(t, admin, state.Admin)
	require.NoError(t, state.Validate())
	require.Error(t, ConfigureOriginsTokenomicsAdminGenesis(cdc, genesis, ""))
}
