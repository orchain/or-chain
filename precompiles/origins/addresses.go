package origins

import (
	"github.com/ethereum/go-ethereum/common"

	"orchain/internal/platform"
)

const (
	// 管理接口与用户侧业务地址分开，保留原有 0901 空位。
	AdminPrecompileAddress = platform.AdminPrecompileAddressHex
	// RegistryPrecompileAddress 是协议规定的 Registry 业务 precompile 地址。
	RegistryPrecompileAddress = platform.RegistryPrecompileAddressHex
	// RunPrecompileAddress 是协议规定的 Run 业务 precompile 地址。
	RunPrecompileAddress = platform.RunPrecompileAddressHex
	// ResourcePrecompileAddress 是协议规定的 Resource 业务 precompile 地址。
	ResourcePrecompileAddress = platform.ResourcePrecompileAddressHex
)

var (
	// 这些 common.Address 是运行时注册静态 precompile 时使用的二进制地址形式。
	// 字符串常量保留给 genesis、配置和文档展示，避免格式化差异导致地址比较出错。
	AdminAddress    = platform.AdminPrecompileAddress
	RegistryAddress = platform.RegistryPrecompileAddress
	RunAddress      = platform.RunPrecompileAddress
	ResourceAddress = platform.ResourcePrecompileAddress

	// BusinessPrecompileAddresses 是本项目自定义业务 precompile 的完整激活集合。
	BusinessPrecompileAddresses = []common.Address{
		RegistryAddress,
		RunAddress,
		ResourceAddress,
		AdminAddress,
	}
)
