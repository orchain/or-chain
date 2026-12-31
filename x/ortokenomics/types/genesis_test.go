package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDefaultGenesisRequiresAdminBeforeMainnet(t *testing.T) {
	genesis := DefaultGenesis()

	require.Equal(t, DefaultParams(), genesis.Params)
	require.Empty(t, genesis.Admin)
	require.Empty(t, genesis.PendingAdmin)
	require.Equal(t, "0", genesis.RewardState.MintedThisYearUor)
	require.Equal(t, "0", genesis.RewardState.Remainder)
	require.ErrorContains(t, genesis.Validate(), "admin")

	genesis.Admin = "origins1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq3xueyj"
	require.NoError(t, genesis.Validate())
}

func TestGenesisValidateRejectsInvalidRewardState(t *testing.T) {
	genesis := DefaultGenesis()
	genesis.Admin = "origins1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq3xueyj"
	genesis.RewardState.MintedThisYearUor = "-1"

	require.ErrorContains(t, genesis.Validate(), "minted")
}
