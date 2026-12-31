package app

import (
	"testing"

	"github.com/stretchr/testify/require"

	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

func TestConfigureOriginsOperatorGenesisWritesBothValidatedModules(t *testing.T) {
	cdc := appAnteTestCodec()
	runOperator := appAnteTestAddress(t, 0x61)
	resourceOperator := appAnteTestAddress(t, 0x62)
	genesis := GenesisState{
		runtypes.ModuleName:      cdc.MustMarshalJSON(runtypes.DefaultGenesis()),
		resourcetypes.ModuleName: cdc.MustMarshalJSON(resourcetypes.DefaultGenesis()),
	}

	err := ConfigureOriginsOperatorGenesis(cdc, genesis, runOperator, resourceOperator)
	require.NoError(t, err)

	var runGenesis runtypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[runtypes.ModuleName], &runGenesis)
	require.Equal(t, runOperator, runGenesis.Params.DefaultRunOperator)
	require.NoError(t, runGenesis.Validate())

	var resourceGenesis resourcetypes.GenesisState
	cdc.MustUnmarshalJSON(genesis[resourcetypes.ModuleName], &resourceGenesis)
	require.Equal(t, resourceOperator, resourceGenesis.Params.DefaultResourceOperator)
	require.NoError(t, resourceGenesis.Validate())
}

func TestConfigureOriginsOperatorGenesisDoesNotPartiallyWriteOnFailure(t *testing.T) {
	cdc := appAnteTestCodec()
	genesis := GenesisState{
		runtypes.ModuleName:      cdc.MustMarshalJSON(runtypes.DefaultGenesis()),
		resourcetypes.ModuleName: cdc.MustMarshalJSON(resourcetypes.DefaultGenesis()),
	}
	originalRun := append([]byte(nil), genesis[runtypes.ModuleName]...)
	originalResource := append([]byte(nil), genesis[resourcetypes.ModuleName]...)

	err := ConfigureOriginsOperatorGenesis(cdc, genesis, appAnteTestAddress(t, 0x63), "")

	require.ErrorContains(t, err, "resource genesis")
	require.Equal(t, originalRun, []byte(genesis[runtypes.ModuleName]))
	require.Equal(t, originalResource, []byte(genesis[resourcetypes.ModuleName]))
}

func TestConfigureOriginsOperatorGenesisRejectsMissingModule(t *testing.T) {
	cdc := appAnteTestCodec()
	genesis := GenesisState{
		runtypes.ModuleName: cdc.MustMarshalJSON(runtypes.DefaultGenesis()),
	}

	err := ConfigureOriginsOperatorGenesis(
		cdc,
		genesis,
		appAnteTestAddress(t, 0x64),
		appAnteTestAddress(t, 0x65),
	)

	require.ErrorContains(t, err, "resource genesis is missing")
}
