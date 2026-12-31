package platform

import (
	"testing"

	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

func TestIsProtectedPayoutAddress(t *testing.T) {
	normalWallet := make([]byte, common.AddressLength)
	for index := range normalWallet {
		normalWallet[index] = 0x7a
	}

	tests := []struct {
		name      string
		address   []byte
		protected bool
	}{
		{name: "empty bytes", address: nil, protected: true},
		{name: "short bytes", address: make([]byte, common.AddressLength-1), protected: true},
		{name: "long bytes", address: make([]byte, common.AddressLength+1), protected: true},
		{name: "zero address", address: make([]byte, common.AddressLength), protected: true},
		{name: "registry precompile", address: RegistryPrecompileAddress.Bytes(), protected: true},
		{name: "run precompile", address: RunPrecompileAddress.Bytes(), protected: true},
		{name: "resource precompile", address: ResourcePrecompileAddress.Bytes(), protected: true},
		{name: "registry module account", address: authtypes.NewModuleAddress(registrytypes.ModuleName), protected: true},
		{name: "run module account", address: authtypes.NewModuleAddress(runtypes.ModuleName), protected: true},
		{name: "resource module account", address: authtypes.NewModuleAddress(resourcetypes.ModuleName), protected: true},
		{name: "normal wallet", address: normalWallet, protected: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// 收款地址会接收不可撤销的激活款；任何确定性不可签名目标都必须在 Resource 写入前被统一识别。
			require.Equal(t, test.protected, IsProtectedPayoutAddress(test.address))
		})
	}
}
