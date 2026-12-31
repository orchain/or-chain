package app

import sdk "github.com/cosmos/cosmos-sdk/types"

func init() {
	// 设置 staking、gas 和本项目主资产使用的基础 denom。

	sdk.DefaultBondDenom = "uor"

	// 设置账户、验证者和共识节点的 bech32 地址前缀。
	accountPubKeyPrefix := AccountAddressPrefix + "pub"
	validatorAddressPrefix := AccountAddressPrefix + "valoper"
	validatorPubKeyPrefix := AccountAddressPrefix + "valoperpub"
	consNodeAddressPrefix := AccountAddressPrefix + "valcons"
	consNodePubKeyPrefix := AccountAddressPrefix + "valconspub"

	// 写入并锁定 Cosmos SDK 全局地址配置，避免运行期继续修改。
	config := sdk.GetConfig()
	config.SetCoinType(ChainCoinType)
	config.SetBech32PrefixForAccount(AccountAddressPrefix, accountPubKeyPrefix)
	config.SetBech32PrefixForValidator(validatorAddressPrefix, validatorPubKeyPrefix)
	config.SetBech32PrefixForConsensusNode(consNodeAddressPrefix, consNodePubKeyPrefix)
	config.Seal()
}
