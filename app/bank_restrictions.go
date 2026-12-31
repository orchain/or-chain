package app

import (
	"context"

	errorsmod "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	evmmoduletypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
	corevm "github.com/ethereum/go-ethereum/core/vm"

	originsprecompile "orchain/precompiles/origins"
)

// IsReservedGenesisWalletAddress 复用运行时的模块和预编译地址名单，避免把创世资金分给系统账户。
func IsReservedGenesisWalletAddress(addr sdk.AccAddress) bool {
	for _, module := range moduleAccPerms {
		if addr.Equals(authtypes.NewModuleAddress(module.Account)) {
			return true
		}
	}
	for _, name := range blockAccAddrs {
		if addr.Equals(authtypes.NewModuleAddress(name)) {
			return true
		}
	}
	_, reserved := originsBlockedPrecompileAddressSet()[string(addr)]
	return reserved
}

// configureOriginsBankSendRestrictions 注册 Origins 链自己的 bank 发送限制。
//
// Cosmos SDK 的 BlockedModuleAccountsOverride 只能处理模块账户名，无法表达 0x 开头的 EVM/precompile 固定地址；
// 因此这里通过 SendRestrictionFn 兜住所有原生 bank SendCoins 路径，防止用户把 uor 转入没有私钥、无法主动转出的 precompile 地址。
func (app *App) configureOriginsBankSendRestrictions() {
	app.BankKeeper.AppendSendRestriction(originsPrecompileBankSendRestriction())
}

func originsPrecompileBankSendRestriction() banktypes.SendRestrictionFn {
	blocked := originsBlockedPrecompileAddressSet()

	return func(_ context.Context, _ sdk.AccAddress, toAddr sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
		if _, blockedPrecompile := blocked[string(toAddr)]; blockedPrecompile {
			// precompile 地址是 EVM 执行入口，不是用户或模块可控账户；
			// 这里用 ErrUnauthorized 与 x/bank blocked address 的错误语义保持一致。
			return nil, errorsmod.Wrapf(sdkerrors.ErrUnauthorized, "Origins protected precompile address %s cannot receive native bank transfers", toAddr.String())
		}

		return toAddr, nil
	}
}

func originsBlockedPrecompileAddressSet() map[string]struct{} {
	addresses := originsBlockedPrecompileAddresses()
	blocked := make(map[string]struct{}, len(addresses))
	for _, address := range addresses {
		// common.Address 与 sdk.AccAddress 都是 20 字节地址；使用原始字节作为 map key，
		// 可以避免测试或早期初始化阶段 bech32 前缀尚未最终配置时出现字符串格式差异。
		blocked[string(sdk.AccAddress(address.Bytes()))] = struct{}{}
	}
	return blocked
}

func originsBlockedPrecompileAddresses() []common.Address {
	addresses := make([]common.Address, 0, len(evmmoduletypes.AvailableStaticPrecompiles)+len(corevm.PrecompiledAddressesPrague)+len(originsprecompile.BusinessPrecompileAddresses))
	for _, address := range evmmoduletypes.AvailableStaticPrecompiles {
		// Cosmos EVM 暴露的静态 precompile 地址使用十六进制字符串配置；
		// 非法地址不应静默写入 blocked 集合，否则会把 0x0 误封并掩盖上游配置错误。
		if common.IsHexAddress(address) {
			addresses = append(addresses, common.HexToAddress(address))
		}
	}
	// Geth 内置 precompile 也没有用户私钥，原生 bank 转账到这些 20 字节地址同样不可取回。
	addresses = append(addresses, corevm.PrecompiledAddressesPrague...)
	addresses = append(addresses, originsprecompile.BusinessPrecompileAddresses...)

	return uniqueCommonAddresses(addresses)
}

func uniqueCommonAddresses(addresses []common.Address) []common.Address {
	seen := make(map[common.Address]struct{}, len(addresses))
	unique := make([]common.Address, 0, len(addresses))
	for _, address := range addresses {
		if _, ok := seen[address]; ok {
			continue
		}
		seen[address] = struct{}{}
		unique = append(unique, address)
	}
	return unique
}
