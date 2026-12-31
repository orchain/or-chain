package platform

import (
	"bytes"

	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/ethereum/go-ethereum/common"

	registrytypes "orchain/x/registry/types"
	resourcetypes "orchain/x/resource/types"
	runtypes "orchain/x/run/types"
)

const (
	// 管理入口只接受零金额调用，不可作为租金等款项的收款钱包。
	AdminPrecompileAddressHex = "0x0000000000000000000000000000000000000904"
	// RegistryPrecompileAddressHex 是 Registry 业务预编译的协议固定十六进制地址。
	RegistryPrecompileAddressHex = "0x0000000000000000000000000000000000000900"
	// RunPrecompileAddressHex 是 Run 业务预编译的协议固定十六进制地址。
	RunPrecompileAddressHex = "0x0000000000000000000000000000000000000902"
	// ResourcePrecompileAddressHex 是 Resource 业务预编译的协议固定十六进制地址。
	ResourcePrecompileAddressHex = "0x0000000000000000000000000000000000000903"
)

var (
	// 下列二进制地址是业务模块、预编译注册和收款目标校验共同使用的唯一事实源。
	// 收款校验不能在 Keeper 与 EVM 层各自维护一份常量，否则地址升级时可能只更新一处并把租金打入不可签名合约。
	AdminPrecompileAddress    = common.HexToAddress(AdminPrecompileAddressHex)
	RegistryPrecompileAddress = common.HexToAddress(RegistryPrecompileAddressHex)
	RunPrecompileAddress      = common.HexToAddress(RunPrecompileAddressHex)
	ResourcePrecompileAddress = common.HexToAddress(ResourcePrecompileAddressHex)
)

// IsProtectedPayoutAddress 判断原始账户字节是否属于不能安全接收租金的确定性地址。
// 激活付款不可撤销；长度异常、零地址、业务预编译和模块账户都没有普通钱包私钥，必须统一拒绝。
func IsProtectedPayoutAddress(raw []byte) bool {
	if len(raw) != common.AddressLength || bytes.Equal(raw, make([]byte, common.AddressLength)) {
		return true
	}

	address := common.BytesToAddress(raw)
	if address == RegistryPrecompileAddress ||
		address == RunPrecompileAddress ||
		address == ResourcePrecompileAddress || address == AdminPrecompileAddress {
		return true
	}

	for _, moduleName := range []string{
		registrytypes.ModuleName,
		runtypes.ModuleName,
		resourcetypes.ModuleName,
	} {
		if bytes.Equal(raw, authtypes.NewModuleAddress(moduleName)) {
			return true
		}
	}
	return false
}
